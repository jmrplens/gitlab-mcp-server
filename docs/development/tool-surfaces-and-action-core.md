# Tool Surfaces And Canonical Action Core

> **Diátaxis type**: Explanation
> **Audience**: Developers and AI agents changing GitLab tool registration
> **Prerequisites**: Familiarity with MCP tools, Go packages, and the project architecture

gitlab-mcp-server exposes the GitLab API through multiple MCP tool surfaces. The
surfaces differ in packaging and discovery behavior, not in the underlying
GitLab business logic.

## Tool Surfaces

| Surface          | Selector                                   |                             Visible MCP tools | Source of action metadata                                              |
| ---------------- | ------------------------------------------ | --------------------------------------------: | ---------------------------------------------------------------------- |
| Individual tools | `GITLAB_MCP_TOOL_SURFACE=individual`       |                 One tool per GitLab operation | Canonical action catalog projected by `RegisterIndividualCatalogTools` |
| Dynamic          | default, `GITLAB_MCP_TOOL_SURFACE=dynamic` | `gitlab_find_action`, `gitlab_execute_action` | Canonical action catalog                                               |
| Meta-tools       | `GITLAB_MCP_TOOL_SURFACE=meta`             | Domain dispatchers with `action` and `params` | Canonical action catalog                                               |

Individual tools, meta-tools, and dynamic tools are now catalog-backed surfaces
over the same action core. Domain packages still own typed handlers,
ActionSpecs, markdown formatting, and compatibility behavior, but the root
individual runtime no longer loops through per-domain `RegisterTools` calls.
`RegisterAll` builds the canonical catalog and projects visible individual MCP
tools from it.

Catalog-first generation for individual tools is the runtime contract. New and
existing individual tools must derive their metadata from specs unless they are
documented non-GitLab standalone surfaces. See
[Catalog-First Individual Tools Policy](catalog-first-individual-tools.md) for
the parity checklist and current generation policy.

## Canonical Action Core

The canonical action core is the intermediate layer between typed GitLab domain
handlers and catalog-backed MCP surfaces.

```mermaid
flowchart LR
        handlers[Typed domain handlers\nand route constructors]
    specs[Domain ActionSpec builders]
  individual[Individual tool metadata\nprojection]
        catalog[Canonical action catalog]
        meta[Visible meta-tools\ndomain dispatchers]
        dynamic[Dynamic tools\nfind / execute]
    manifest[Tool manifest resources]
  docs[Generated docs\nLLM indexes and snapshots]
    audits[Catalog audits\nand snapshots]

    handlers --> specs
  specs --> individual
    specs --> catalog
        catalog --> meta
        catalog --> dynamic
    catalog --> manifest
  specs --> docs
    catalog --> audits
  specs --> audits
```

The core pieces are:

| File                                          | Responsibility                                                                                                                |
| --------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| `internal/toolutil/action_spec.go`            | Canonical per-action metadata model, validation, defensive cloning, compatibility policy, and route/catalog projection        |
| `internal/toolutil/action_spec_individual.go` | `ActionSpec` projection into individual `mcp.Tool` metadata and schema/annotation policy                                      |
| `internal/toolutil/meta_tool.go`              | Route primitives such as `ActionRoute`, `ActionMap`, schema helpers, destructive confirmation dispatch, and `MakeMetaHandler` |
| `internal/tools/actioncatalog/catalog.go`     | Canonical action catalog data model, deterministic ordering, filters, and `domain.action` IDs                                 |
| `internal/tools/actioncatalog/group_spec.go`  | `CatalogGroupSpec`, `SurfaceKind`, group validation, group option projection, and compatibility alias conflict checks         |
| `internal/tools/action_specs.go`              | Deterministic collector for domain `ActionSpec` builders, including Enterprise and GitLab.com gating                          |
| `internal/tools/action_catalog.go`            | Builds the canonical catalog from collected `ActionSpec` groups and the generated manifest                                    |
| `internal/tools/meta_catalog.go`              | Registers visible meta-tools from catalog groups                                                                              |
| `internal/tools/dynamic/register.go`          | Builds the dynamic registry, find output, internal search/describe helpers, and execute dispatch from the catalog             |
| `internal/tools/dynamic/standalone.go`        | Adds dynamic-only catalog actions that do not fit the normal meta route model                                                 |
| `cmd/audit_catalog_first`                     | Generates source-discovered ActionSpec coverage inventory across individual, meta, dynamic, and standalone surfaces           |
| `internal/tools/actiongrants`                 | The generated fine-grained table (`table_gen.go`) and its readers; the catalog sets each action's `FineGrained` from it       |
| `internal/tools/toolvisibility`               | The post-registration pass, and the per-tool action sets, listing middleware and call middleware of a fine-grained session    |

The catalog stores executable routes with input schemas, output schemas,
destructive flags, read-only status, icons, descriptions, aliases, tags, usage
hints, related actions, schema resource links, individual-tool compatibility
metadata, content policy placeholders, and formatters. Dynamic action IDs use
stable `domain.action` names such as `project.create`, `merge_request.list`,
and `repository.file_get`.

Every normal GitLab API action in the catalog is now backed by an `ActionSpec`.
Every normal individual GitLab API tool derives its MCP metadata from an
`ActionSpec` projection. The only documented source-level exception is the
dynamic catalog find/execute surface.
Standalone dynamic actions such as `discover_project.resolve` and interactive
elicitation flows are added through their own spec builders before dynamic mode
registers visible tools.

## Final Model Vocabulary

The catalog-first runtime uses these model terms consistently:

- `ActionSpec`: one executable GitLab action, including the typed route,
  action name, behavior annotations, ownership, individual-tool projection
  metadata, discovery hints, result policies, validation notes, and
  compatibility policy.
- `CatalogGroupSpec`: one visible catalog group or utility surface. It declares
  the MCP tool name, title, description, icons, base dynamic domain, ownership,
  edition gates, GitLab.com-only gates, capability requirements, surface kind,
  and owned actions.
- `SurfaceKind`: an explicit classification for catalog and non-catalog
  surfaces. Valid values are `gitlab-action`, `meta-group`,
  `dynamic-controller`, `runtime-utility` and `interactive-utility`.
- `SurfaceToolSpec`: the metadata contract for visible tools that are not
  ordinary GitLab API actions, such as the dynamic controllers
  (`internal/tools/dynamic/surface_specs.go`), the interactive elicitation
  flows and the server-maintenance tool (`internal/tools/surfaces`).
- Compatibility alias: an action-level alias with `Alias`, `Target`, `Source`,
  `Searchable`, `Deprecated`, `RemovalVersion`, and `Reason`. These replace
  hardcoded action-specific Dynamic aliases as the owned metadata source.
- Parameter alias: an action-scoped parameter alias with the same policy fields
  as compatibility aliases. Parameter aliases must target an input schema
  property owned by the same action.
- Surface controller: a visible controller tool that orchestrates catalog
  actions rather than representing one GitLab API endpoint, for example Dynamic
  find/execute.
- Runtime utility: a non-GitLab helper tool that supports the server runtime or
  user workflow. Runtime utilities need explicit surface classification,
  capability requirements when applicable, and guardrail tests.

## Registration Flow

`cmd/server/main.go` selects one tool surface when the server is created.

```mermaid
flowchart TD
    server[cmd/server.createServer]
    selector{Selected tool surface}

    server --> selector

    selector -->|individual| registerAll[internal/tools.RegisterAll]
    registerAll --> buildIndividual[internal/tools.BuildActionCatalog]
    buildIndividual --> collectIndividualSpecs[internal/tools.CollectActionSpecs]
    collectIndividualSpecs --> generatedManifest
    buildIndividual --> individualProjection[internal/tools.RegisterIndividualCatalogTools]
    individualProjection --> visibleIndividual[Visible individual tools]

    selector -->|meta| buildMeta[internal/tools.BuildActionCatalog]
    buildMeta --> collectSpecs[internal/tools.CollectActionSpecs]
    collectSpecs --> generatedManifest[action_specs_manifest_gen.go]
    buildMeta --> registerMeta[internal/tools.RegisterMetaCatalog]
    registerMeta --> metaTools[Visible domain meta-tools]

    selector -->|dynamic| buildDynamic[dynamiccatalog.Build]
    buildDynamic --> collectDynamicSpecs[internal/tools.CollectActionSpecs]
    collectDynamicSpecs --> generatedManifest
    buildDynamic --> standalone[dynamic.AddStandaloneCatalog]
    standalone --> dynamicTools[dynamic.RegisterCatalogFindExecuteTools]
    dynamicTools --> twoTools[gitlab_find_action\ngitlab_execute_action]
```

## Action Spec Builder Ownership

Action spec builders are the boundary between domain handler packages and the
canonical action catalog. A builder owns route wiring, aliases, tags, usage
hints, related actions, parameter guidance, read-only status, destructive route
classification, individual-tool compatibility metadata, and Enterprise/Premium
route injection for one visible catalog group.

Target builder rules:

- A builder must return `[]toolutil.ActionSpec` or catalog metadata derived from
  specs; it must not require a live MCP server to produce routes.
- Building the catalog must not register MCP tools as a side effect. Visible
  tool registration belongs to `RegisterMetaCatalog` for meta mode and
  `dynamic.RegisterCatalogFindExecuteTools` for dynamic mode.
- Builders may stay in `internal/tools` while they depend on many domain
  packages. Domain-local `ActionSpecs` functions are preferred when one package
  owns the action semantics; central aggregation builders remain appropriate for
  visible groups that span many packages, such as `gitlab_admin` or
  `gitlab_group`.
- `action_specs_manifest_gen.go` is generated from the source-defined
  `build*ActionSpecs` aggregation builders. Add or remove a builder in source,
  then run `make gen-action-catalog-manifest`; CI and audits should use
  `make check-action-catalog-manifest` or `cmd/audit_catalog_first` to
  fail when the manifest is stale.
- Domain packages should expose typed handlers, markdown formatters, and
  `ActionSpecs` without importing `internal/tools/actioncatalog`. Catalog
  projection and visible tool registration belong to the central
  `internal/tools` layer.
- Package-level `RegisterMeta` functions are no longer an approved runtime
  registration pattern. Ordinary GitLab API operations should flow through
  ActionSpecs, the generated builder manifest, `BuildActionCatalog`, and the
  catalog-backed surface registrars.

Current direction: keep the catalog composition in `internal/tools`, keep
domain-owned spec builders close to their handlers, and use central aggregation
only when a visible meta group intentionally spans multiple packages.

## Standalone Dynamic Actions

Most dynamic actions come from the canonical catalog built directly from specs
and the generated builder manifest. A small set of actions are added only for
dynamic mode because they are standalone tools or interactive flows rather than
normal meta-tool actions.

Current standalone dynamic additions live in `internal/tools/dynamic/standalone.go`:

- `discover_project.resolve` from `gitlab_discover_project`.
- `interactive.issue_create`, `interactive.mr_create`, `interactive.project_create`, and `interactive.release_create` when read-only mode and exclusions allow them.

The meta and individual surfaces register the same utilities as tools of
their own, beside a catalog that carries none of them, and
`toolvisibility.Apply` narrows them after registration. An `ExcludeTools`
entry reaches them by the catalog's own rule on all three surfaces: the group
name (`gitlab_interactive`, `gitlab_discover_project`), the tool name and the
canonical action ID remove the same tools everywhere, because every path asks
`surfaces.ExcludedToolSpecs`, which assembles the specs into a catalog of their
own and puts them to `actioncatalog.Catalog.FilterExcludedToolNames`. Do not
add a matcher of your own for them: the three copies this replaced had drifted
apart until the canonical ID removed a guided flow on no surface at all.

Do not add dynamic-only copies of ordinary GitLab API operations. Add ordinary
operations through the owning domain's `ActionSpecs` and the route definitions
that feed the canonical catalog.

## Filtering And Policy Order

Filtering must happen before a catalog-backed surface exposes actions to a
client. The relevant policies are:

- Enterprise/Premium and GitLab.com-only catalog selection.
- `ExcludeTools` configuration, one rule for catalog and standalone actions. An
  entry that names neither is reported by `tools.ExcludeFromCatalog` with a
  WARN, never refused, since one configuration is reused across tiers. The
  WARN is written whenever a shared catalog is built, which is once per
  catalog key: at startup on stdio, and in HTTP mode the first time each key
  is built. The key carries the tier (detected per pool entry unless `--tier`
  pins it), the instance class and the part of the credential's scopes that
  narrows the catalog, so one HTTP deployment can write the WARN several
  times, and an entry reported as naming nothing for one caller's tier may
  still remove actions for another's. It also names the dynamic
  surface's own `gitlab_find_action` and `gitlab_execute_action`, although the
  pass over registered tools removes them there by name, because
  `ExcludeFromCatalog` knows no surface and on the other two those names do
  name nothing.
- Token-scope filtering.
- `GITLAB_MCP_READ_ONLY` / `--read-only` filtering.
- A fine-grained session's narrowing, per request (below).
- `GITLAB_MCP_SAFE_MODE` / `--safe-mode` previews.
- Capability surface selection for resources and prompts.

Dynamic mode builds a filtered catalog before constructing the dynamic registry,
so search and execute cannot see hidden actions. Meta mode registers visible
meta-tools from the filtered catalog. After tools are registered, the server
exposes `gitlab://tools` and `gitlab://tools/{id}` as the public, surface-aware
manifest for accepted call shapes and input schemas.

What the filters withheld is recorded, so a call naming one of those actions
is answered with its cause rather than as unknown. The record is
`actioncatalog.Withheld`, which holds the token-scope, operator and tier
causes, and the credential kind of a session the OAuth verifier knows to be
authenticated by an OAuth access token, which GitLab refuses the calling
token's own revocation and rotations, the model registry's package files and
the package registry routes that read a personal access token only where a
package manager sends one whatever its scopes (issue 1238,
`WithheldActions.ByCredentialKind`, register
row AUT-009; the routes are marked in the generated table from
`cmd/gen_action_grants`' declarations), and writes the one sentence every
surface answers with
(`Withheld.Message`); `tools.WithheldActions` carries the lists out of the
catalog builders. `FilterActionCatalog` files an action the credential kind
withholds under the kind whatever scope the credential lacks besides: the
kind step runs after read-only mode and before the `read_api` reach step, and
the admin_mode group step files such an action under the kind too, each entry
carrying the scopes the personal access token must hold, since reauthorizing
an OAuth token only yields another one GitLab refuses. Where the deployment's
door refuses every personal access token (`ServerConfig.PersonalTokensRefused`,
OAuth mode with `--oauth-client-uid`, register row ADM-004) the answer asks
the operator instead. The dynamic registry answers from it in execute. The meta
surface answers from it too (issue 1282), and before the SDK refuses the
action as a value outside the tool's enum: `SharedMetaCatalog` records
`ByTier` beside the filter's lists, `tools.MetaActionKeys` maps each meta
tool's route names and historical spellings to canonical IDs from the
catalogs the narrowing started from (the base catalog and the actions the tier
removed), and `toolvisibility.ToolActions.Withhold` attaches both to the
per-server index the fine-grained checks read. `NarrowedCallMiddleware` reads
the action argument of a call to a registered meta tool, and when the group
does not route it and the record holds it, answers with the cause, labeled for
the call's revision and counted as an unknown action. It runs inside the rate
limiter and the fine-grained call check and before the argument limit, waits
for the readiness gate like the fine-grained check, gives way to the refusal a
gate holds for a stdio token below the admission minimum (register row
ADM-001), as both checks do, and hands the same answer
to the meta dispatcher through `toolutil.WithWithheldAnswer`, which
`validateMetaToolInput` consults before it calls an action unknown. Two
answers stay as they were: an action the operator excluded by name is never
recorded, so its tool's enum refuses it (AUT-004), and a group withheld whole
is a tool never registered, which the SDK answers `unknown tool`.

A param the tier pruned from a served action's schema is refused the same
way, with its tier, rather than sent or refused as unknown (issue 1239,
register row AUT-003). `pruneSpecFieldsByTier` records what it pruned from
the input on the route (`ActionRoute.TierPruned`, from
`toolutil.TierPrunedFields`), and `toolutil.TierPrunedParams` reads a call's
params against it after the compatibility aliases resolve, so an alias of a
served param is never refused. The meta dispatcher refuses before
`UnmarshalParams`, which would decode the param into the input type, where
the field still exists, and send it; the guarded handler of the full and
compact modes refuses before the action's definition calls it unknown;
dynamic execute refuses before its "Unknown params" list; and
`NarrowedCallMiddleware` answers an individual or meta call before the SDK
validates it, reading the call's names with a streaming decoder and decoding
the params only when one is pruned, and logs it under the name the answer
calls it by, `tool/action` on meta as the dispatcher does. The index it reads
is narrowed to the tools the registration listing holds
(`ToolActions.KeepRegistered`), since the individual catalog still carries
the writes `toolvisibility.Apply` removes from a read-only server, and a call
to one of them is the SDK's `unknown tool`. All four word it with
`toolutil.TierPrunedParamsRefusal`, which shares the tier clauses with the
withheld action's answer (`toolutil.TierRequired`, `SessionTierClause`,
`TierWayOut`); the session's tier reaches the dispatcher through
`toolutil.WithSessionTier`, which the middleware installs from
`ToolActions.ServedAt`. The pruning and the refusal follow structs and lists,
so a paid member of an object or of a list's entry is left out of the served
schema and refused by its path, such as `filters.weight`. One that says nothing
(`null`, `""` or an empty list) is let through, since the handler sends nothing
for it. `toolutil.DropEmptyTierPruned` takes it out of the call, in the
middleware before the SDK holds the arguments to a schema that does not have it,
and in dynamic execute before the params are decoded, since an empty text is no
value for a number.

`ActionRoute.WithMemberNeeds` declares what no struct tag can say: a member of
an object the caller fills, and one value of a param, by the path
`toolutil.ValuePath` or `toolutil.ListValuePath` spells
(`sort=WEIGHT_ASC`, `types[]=EPIC`). `pruneSpecFieldsByTier` takes the value out
of the `enum`, and out of the description and the guidance where they state it,
and the same four places refuse a call that sends it. The refusal then asks for
a value the schema lists, since the param may be required. See
[Tier Gating](tier-gating.md#the-build-of-the-instance).

A required member left out of an object or of a list's entry is refused by its
path too, before the confirmation and before the handler runs.
`toolutil.MissingNestedParamsRefusal` answers for the meta dispatcher and for
dynamic execute, which hold a call to its top-level names only without it. Keys
that differ in case alone fill one field, one over the other, so they are judged
as the one value the decoder makes of them. The members a call may leave out are
in `nestedRequiredExemptions`, each with its reason: such a call is sent, and
`release.link_create_batch` creates the links that are complete.

Every filter above but one is applied to the catalog, before anything is
registered, and keyed on what the configuration shape holds. The fine-grained
narrowing cannot be: a fine-grained token's grant is a value its caller mints,
so it never reaches a catalog, shape or manifest key, and one server serves a
classic token and any number of fine-grained ones. It is applied per request
instead, at the points the next section names, over the surface the other
filters left.

## Fine-grained Sessions

A fine-grained personal access token is judged per action against what GitLab
declares ([ADR-0024](adr/adr-0024-fine-grained-token-authority-per-action.md)).
The requirement of every action is derived from its handlers and joined to
GitLab's record by `cmd/gen_action_grants`, which writes it as
`internal/tools/actiongrants/table_gen.go`; nothing is written by hand on an
`ActionSpec`.

- **The field.** `actioncatalog.Action` carries `FineGrained
  *finegrained.Requirement`, set from `actiongrants.Requirement` by canonical
  ID wherever an action is added to a catalog, the standalone actions that join
  one after it is built included. It is one pointer into the one table, the same in every
  shared catalog. `gitlab://tools/{id}` serves it, worded by
  `finegrained.Table.Describe`, as the `fine_grained` block of every session.
  The decision reads the table by ID and never the field, so an action that
  joined late is still judged.
- **The authority.** A fine-grained credential's client carries a
  `*finegrained.Authority` (`gitlabclient.Client.SetAuthority`, read back with
  `gitlabclient.AuthorityFrom(ctx)`), built per pool entry, or once per process
  on stdio, and replaced whole on a re-read. A classic token's client carries
  none, and every point below returns at once for it. `Authority.Lists(id)` is
  the listing verdict and `Authority.Decide(id)` the call verdict, with the
  missing permission groups and the parts served empty; an ID the table has no
  row for is listed and callable (unknown authority, `INV-008`).
- **The call middleware.** `toolvisibility.CallMiddleware` answers a
  `tools/call` to an individual, meta or standalone tool whose action the
  session may not call, with `Authority.WithheldText`, before the argument limit
  and the SDK's schema validation, so one cause gets one refusal whatever the
  arguments. It is added after `toolutil.AttachArgumentLimits` and before the
  rate limiter in `cmd/server`, so it runs inside the rate limiter and the
  held-call count: a withheld call spends one rate token and charges no failure
  budget. A meta tool's `action` member is read alone with a streaming decoder
  and resolved through the group's routes as the meta handler resolves it; a
  call it cannot name is left to the dispatcher.
- **The dispatcher check.** `toolutil.FineGrainedRefusal` is called by every
  dispatcher before anything it does on the action's behalf: the meta handler
  after it resolves and validates the action and before destructive
  confirmation and the route's safe-mode preview, the individual handler before
  safe mode, dynamic execute right after it resolves the action and before
  parameter validation, and the standalone handler first. A withheld write is
  therefore never offered for confirmation or previewed. The canonical ID
  reaches the dispatchers as `toolutil.ActionRoute.ActionID`, set by the catalog
  for every action. It logs the refusal class `toolutil.RefusalFineGrained`
  (`fine_grained`). On dynamic execute it is the only check, since execute's
  schema is a string and an object and refuses nothing a withheld action would
  be answered for.
- **The listing middleware.** `toolvisibility.ListingMiddleware` narrows a
  fine-grained session's `tools/list`: an individual or standalone tool whose
  action is not listed is dropped, a meta tool only when no action of its group
  is, and the dynamic surface's two tools never. It copies the SDK's result with
  the tools replaced, so the cursor, the cache scope and `_meta` survive. It is
  added right after the rate-limit block, so it runs outside the rate limiter:
  `RTC-007` charges the next listing up front with what the last one carried,
  and a filter inside the limiter would let one narrow grant lower what other
  credentials' wide listings are charged. The per-tool action sets it reads
  (`toolvisibility.NewToolActions`) are computed once per server at
  registration, narrowed to the tools the registration listing holds.
- **Find and the manifest.** `gitlab_find_action` leaves out of a fine-grained
  session's results what it may not list, before the limit is applied, and
  `gitlab://tools` is narrowed per read with the same per-tool sets, a copy of
  the shared snapshot. `gitlab://tools/{id}` of an action the listing leaves out
  is served with a `withheld` block rather than as not found.
- **The notes.** `toolutil.FineGrainedNotes` adds to a served answer the next
  steps that say what GitLab left empty for the credential
  (`Authority.DegradedNote`), that a GraphQL not-found may be the grant
  (`NullNote`) and that a GraphQL empty list may be the grant (`EmptyNote`). A
  part the document selects only for a call that names it in `include`
  (`Element.Include`) is left out of the note of a call that did not. A
  safe-mode preview gets none.
- **The server's own listings** are never narrowed: each filter returns the
  whole surface under `toolutil.IsInternalInspection`, so the registration pass
  (`toolvisibility.Apply`), the tool count and the `gitlab://tools` snapshot see
  every tool. On stdio the authority is attached after registration and before
  the readiness gate opens, so the first `tools/list` a client sends is already
  narrowed.

Resources, prompts, completions and subscriptions are not narrowed: each reads
GitLab over REST with the caller's credential, and GitLab's own `403` answers
what the grant does not reach.

The words of every refusal and note live in `internal/finegrained`, so every
surface says the same thing; they name actions by canonical ID and never by a
`gitlab_*` tool name, which `make check-action-ids` holds. Register rows
`AUT-007` (what no fine-grained token can reach) and `AUT-008` (what the grant
does not reach) declare the sites, and `make check-tenancy` holds them.

## Tool Manifest Resources

Every runtime tool surface registers the same public manifest resources:

```text
gitlab://tools
gitlab://tools/{id}
```

The manifest payload adapts to the active surface selected at startup. Dynamic
entries use canonical `domain.action` IDs such as `project.get`; meta entries
use `{tool}.{action}` IDs such as `gitlab_project.get`; individual entries use
the direct tool name such as `gitlab_project_get`. Compatibility helpers for
older `gitlab://schema/*` resources remain isolated in package tests, but they
are not registered by the production server.

## Served Input Schemas

No tool any surface registers carries a combinator or a conditional at the
root of its `inputSchema`: no `allOf`, `anyOf`, `oneOf`, `not`, `if`, `then` or
`else`. The Anthropic Messages API refuses a request whose `tools` array
holds a tool with `oneOf`, `allOf` or `anyOf` at the top level of its
`input_schema`, with a 400 that names that tool by its index
(`tools.N.custom.input_schema: input_schema does not support oneOf, allOf, or
anyOf at the top level`). A client that passes the schemas it lists to that
API as they are fails every request carrying one such tool, and one that
sends its whole tool list with every request can make no call at all; a
client that drops such a tool instead, as a current Claude Code is reported
to, loses it without a word. Azure OpenAI and OpenAI's strict mode refuse a
root `anyOf` as well, and the strict subsets those providers and Gemini accept
have no `not` or conditionals at all. A combinator nested inside a property or
an item is no root and is served as it is.

The rule a root combinator stated stays as catalog data, in the action's
`Route.InputSchema`: `toolutil.SchemaAnyOfRequired` and
`toolutil.SchemaOneOfRequired` write it there, and find's
`required_params_any_of` and `required_params_exclusive`, the `gitlab://tools`
manifest (whose individual entries read it from the catalog action the tool
runs) and the generated tool reference read it from there. What enforces it is
the handler, before it sends anything, which is the one place every surface
reaches: an action with such an override refuses a call naming none of the
names, or more than one for `SchemaOneOfRequired`, in words that name them.
`TestEveryRootAlternative_IsRefusedByTheHandlerBeforeAnyRequest` in
`internal/tools` drives every action of the Ultimate catalog that states
alternatives at its root through its own handler, with no name of any group
and, for exclusive groups, with two, and fails on one that sends a request or
refuses without naming the groups.

Each surface keeps the rule in one place:

- **Individual and standalone tools**: `individualInputSchema` in
  `internal/toolutil/action_spec_individual.go`, the projection of every one of
  them, drops the root keywords from the served copy. A destructive action asks
  for confirmation before its handler runs, so the individual tool refuses a
  call completing none of the alternatives before it asks, in the words the
  dynamic execute uses (`actioncatalog.UnmetAlternatives`, which both read),
  rather than having a user approve a call the handler then refuses. Like the
  dynamic execute it counts a name by its presence and leaves a call naming two
  groups of a `oneOf` to the handler. On the meta tool, under every mode,
  such a destructive call is still confirmed before its handler refuses it.
- **Meta tools**: the `opaque` envelope carries none. The `compact` and `full`
  envelopes serve each action's params schema under `$defs`, named after the
  action, and `toolutil.addMetaTool` holds a call's `params` to the definition
  of its action before the dispatcher runs, which is the check a root `allOf`
  of `if`/`then` conditionals used to make through the SDK. A call that leaves
  `params` out is held to it as an empty object. The definition is held
  without the combinators and conditionals at its root, as the individual
  projection serves the action's schema, so a call completing none of the
  alternatives an action states, or two of a `oneOf`, reaches the handler and
  is refused in its words, which name the parameters, rather than with the
  validator's `oneOf: did not validate against any of [<anonymous schema>
  ...]`, which names none (issue 1884). The lockdown and the
  pagination bounds descend `$defs`, so the served definitions are closed and
  bounded as the conditionals' were. No keyword of the envelope refers to the
  definitions, and a client that drops the definitions nothing refers to, as
  Codex and the LangChain tool adapters do, shows its model the `opaque`
  envelope in either mode, so the `params` description also names
  `gitlab://tools/{tool}.{action}`, which serves the same schema. The server
  holds the call to the definition either way.
- **Dynamic tools**: `gitlab_find_action` and `gitlab_execute_action` are
  reflected from structs and carry none. The schema find returns for an action
  is a tool result, not a tool definition, and keeps the catalog's.

`TestCreateServer_ServedInputSchemas_CarryNoRootCombinator` in `cmd/server`
lists every surface at every tier, the meta surface under each parameter-schema
mode, the individual surface under safe mode, and GitLab.com's individual
surface and meta surface under each mode, through the chain the binary
installs, and fails on a tool that carries one. `make check-surface-quality`
gates the same rule as `input-schema-root`, over the individual and meta
listings, the meta surface under `compact` and `full` on both instance
classes, the dynamic pair and GitLab.com's individual and default meta
surfaces. This server offers the Orbit reads and group and user writes on
GitLab.com only, where its live tests run them (GitLab also serves the
reads, `orbit.update` and `orbit.update_settings` on a self-managed or
Dedicated instance whose Orbit service is configured and whose license makes
it eligible, and issue 1225 tracks verifying them there, while GitLab
refuses `orbit.start_trial` there, since such an instance's trial is
`orbit.instance_start_trial`), which is why GitLab.com's meta surface is read
under every mode.

### Secret input fields

An input field that carries a credential (a token, a password, a key, a
CI/CD variable's value, a webhook's URL, URL variable or custom header, a
secure file's content) carries the `secret` tag, at whatever depth the input
type holds it: a nested struct, the struct a slice or map holds, or a
promoted embed. The tag drives two things, both in
`internal/toolutil/secret_params.go`: a safe-mode preview echoes what it
names as `REDACTED` (`RedactSecretParams` on the dispatcher surfaces,
`RedactSecretArguments` on the individual one), so a blocked call does not
hand the credential back to the model and the client's transcript (issue
2000), and the input schema marks `writeOnly` what it makes secret as a
whole value. A secret left empty stays empty in the preview.

The tag's value says what of the field is secret:

- `secret:"true"`: the whole value, whatever its type. A struct, slice or map
  tagged so is redacted as one value, and an embed tagged so makes every
  member it promotes secret. A webhook URL is tagged so rather than `url`,
  because a receiver such as Slack carries its token in the path.
- `secret:"values"`: every element of a list, or every value of an object a
  Go map decodes from, with the keys left visible, for a map of CI/CD
  variable names to their values.
- `secret:"names"`: the members of a free-form object whose names read as a
  credential, at any depth, for a map passed to GitLab as sent, such as an
  integration's configuration or the application settings. A name is read by
  `toolutil.IsCredentialName`: in snake_case, with camelCase, hyphens and
  dots as word breaks, it holds a credential word (`token`, `password`,
  `secret`, `jwt`, `dsn`...) or spelling (`api_key`, `private_key`,
  `service_account_json`, `license_key`, `user_key`, `connection_string`...),
  or ends in `webhook`, and its last word does not make it a fact about one
  (`_id`, `_at`, `_deadline`, `_enabled`, `_name`...). Text, an object or an array under
  such a name is redacted, a number only when the name ends in the
  credential (`password` but not `minimum_password_length`), and a switch
  never. A few words count only as the last one (`webhook`, `pass`, `pin`,
  `authorization`, `bearer`), so `db_pass` reads as a credential and
  `pass_through` does not, and `secret_id`, a Vault AppRole's credential,
  reads as one although `_id` is metadata elsewhere. A member whose name
  ends in `url` or `uri` has the credentials of its URL redacted as `url`
  redacts them, whatever the rest of its name says, and so does any other
  value that is itself a URL with a scheme, or a comma-separated list of
  them, such as the application setting `ci_telemetry_otel_endpoint`.
- `secret:"url"`: the user information, query values and fragment of a URL,
  keeping its scheme, host and path, for a mirror's remote, an import's
  source or an export's upload destination. A URL it cannot read that way is
  redacted whole: one that does not parse, one `url.Parse` reads as opaque
  (`oauth2:glpat-...@host/r.git`, whose token lands in the opaque part), and
  one with no host whose text holds an `@` (`glpat-...@host/r.git`,
  `https:/user:token@host/r.git`), whose user information lands in the path.
- `secret:"by_name"`: the whole value of a field when its object's `name`
  member reads as a credential, for a list of name and value pairs such as a
  pipeline schedule's inputs, where the name is a value rather than a member
  name `names` could read.

Any other value is read as `true`, so a mistyped mode redacts more rather
than nothing. Only `true` and `values` mark the schema, since the other modes
leave the rest of the value ordinary data. Beside what a type declares, a
preview reads a member the type does not declare, at any depth a struct
describes, as `names` reads a free-form object's member, because the meta
surface hands the preview the parameters before anything refuses an unknown
one. A raw argument object that names a member twice is re-encoded as the
handler would have decoded it, never echoed as sent. A raw tool handler
receives its arguments unvalidated, so the individual surface's wrapper can
be handed something other than an object: an object sent as a JSON string is
read as that object, and an array, a scalar or bytes that do not parse are
echoed as `null` when the input type declares a secret.

`writeOnly` reaches the served schemas of the individual tools and the
per-action `$defs` of the meta tools under `GITLAB_MCP_META_PARAM_SCHEMA=full`,
which `TestServedInputSchemas_SecretFields_AreWriteOnly` holds; the `compact`
definitions keep only a parameter's type, enum and `additionalProperties`, and
`opaque` serves no per-action schema.

`TestActionInputs_SecretNamedFields_CarryTheSecretTag` in `internal/tools`
reads every action input of both instance classes and fails on a field
`credentialFieldReason` reads as a credential that carries no tag: in any
input, a field named like a credential or the value of a CI/CD variable,
webhook URL variable or header; in the input of a write, also a field whose
`jsonschema` description says it carries one (`secretDescriptionPhrases`), a
free-form map, the value of a struct that also declares a name, and a URL of
an input whose package-qualified type name holds one of `secretURLDeclarers`
(mirror, import, export, upload, hook), so every URL of `systemhooks` or
`bulkimports` counts through the package whatever its type is called. A
field named `value` that is none of the values above is read by the same
rules as any other. A field that only reads like one (a keyset
`page_token`, an upload's path `secret`) is excused in
`secretNamedFieldExceptions` with its reason, and an excuse that matches
nothing fails too. Every tag must name a mode, and `secretFieldExpectations`
pins each field a review found untagged to the mode it carries, so removing
its tag or changing its mode fails even if the rule were narrowed again.
`TestUntaggedSecretFields_PlantedFields_ReportEachReason` holds the rule
itself to planted inputs, one per reason, so a narrowed rule cannot pass on
the catalog alone.

### Served enums

Every `enum` a served input schema carries, at any depth, is a list of
non-empty strings. Gemini's function declarations take a tool's schema either
as JSON Schema or mapped onto Gemini's own OpenAPI-style `parameters`, whose
`enum` holds strings only, and a client making that mapping has its whole
request refused with a 400 for an enum on an integer (`enum: only allowed for
STRING type`) or an empty string in one (`enum[0]: cannot be empty`), so one
such property among the tools it lists makes every call fail (issue 1508).
The integer access levels, the protected environment levels that listed
`null`, and the health status that listed `""` to remove it were the cases.

The catalog keeps such an enum: the action's `Route.InputSchema`, find, the
`gitlab://tools` manifest and the generated tool reference read it as data.
The served copy does not: `individualInputSchema` and the meta `full`
definitions drop it with `toolutil.dropUnservableEnums` and state its values
in the property's description ("One of: 0, 30, 40."), unless the description
already names every one, and the meta `compact` definition writes them as a
description of its own. What holds a call to the set is the handler:
`toolutil.NewActionSpec` wraps every route whose schema states such an enum
with `guardUnservableEnums`, which reads the params as the handler decodes
them (aliases resolved, numbers coerced) and refuses a value outside the set
before the handler runs, naming the parameter, the value and the values it
takes. An object or a list sent where a member belongs is named by its kind
and a scalar is cut to 64 runes, since the dynamic and meta surfaces check no
schema type and the refusal reaches the model and the log line. A null
property is a parameter left out and is never refused; a null list element,
which decodes to 0, is judged like any other value. This runs on every
surface, the dynamic execute included, which validates nothing against a
schema.

Safe mode and the destructive confirmation answer without running the
handler, so the guard's question is also asked before them: the individual
dispatcher, the meta handler and the dynamic execute each call
`toolutil.UnservableEnumRefusal` before the safe-mode preview and the
confirmation, and refuse in the guard's words rather than preview a call that
cannot run or ask a person to approve it. The handler keeps its guard as the
backstop for a call that reaches it any other way.

A value that used to be an enum member only to mean "remove" moves to a flag:
`clear_health_status` on `group.epic_update` and `issue.work_item_update` removes the
health status, is refused beside `health_status`, and an empty `health_status`
is refused with a pointer to it.

`TestEveryUnservableEnum_IsRefusedByTheHandlerBeforeAnyRequest` in
`internal/tools` drives every such enum of the self-managed and GitLab.com
Ultimate catalogs with a value outside it through the catalog handler and
fails on one that sends a request or refuses without naming the parameter.
`TestCreateServer_ServedInputSchemas_CarryOnlyStringEnums` in `cmd/server`
lists the same surfaces and modes as the root-combinator case and fails on a
served enum of any other kind, and `make check-surface-quality` gates the rule
as `input-schema-enum` over the same listings as `input-schema-root`.

#### A blank given for a closed parameter

A client that fills every field of a form sends `""`, or `null`, for a
parameter its user left empty. The handler decodes that to what it decodes an
absent key to, so before the parameter had an enum the call ran, and an enum
that is held to the call refuses it. The blank cannot be a member, for the
reason above, so the surfaces that hold a call to a schema drop the key
first: `toolutil.ClosedBlanks`, read from the action's input schema and the
Go type its handler decodes into, runs in front of the params check of the
meta `compact` and `full` modes and in a receiving middleware
`tools.RegisterIndividualCatalogTools` adds, since on the individual surface
the SDK validates the arguments before the handler sees them. The dynamic
surface and the meta `opaque` mode hold a call to no schema and need nothing.

It drops only what the handler could not tell from an absence: an empty
string for a plain string field and a null for a pointer, of an optional
parameter with a served enum, in a nested object or an object of a list too.
An empty string for a `*string`, which the handler sends as given, a null for
a `toolutil.Nullable`, which asks for a removal, a blank for a required
parameter and a blank element of a list are all left for the schema to judge.
`TestCreateServer_ClosedInputs_LeftBlank_AreLeftOut` holds every surface to
it.

A field an input does not have can still mean something: an entry `id` belongs
to a protected branch rule that is there, and a new rule has none. An input
that knows says so with `toolutil.UnknownFieldHinter`, and the reason follows
the refusal on every surface. The SDK would answer such a call first where it
holds it to a schema, with "unexpected additional properties" and no more, so
`toolvisibility.NarrowedCallMiddleware` asks `toolutil.UnknownFieldRefusal`
before it.

### Served arrays

Every array a served input schema carries, at any depth, says what it holds in
an `items` object, since the function calling of OpenAI and of Gemini refuses a
whole request for one that does not. A schema reflected from a Go type always
has it; one written by hand, such as the members `UpdateSettingsProperties`
gives the application settings, has to write it. The meta `compact` mode is
outside the rule: its definitions keep the type of each property and say what
a list holds only where its elements have an `enum`.
`TestCreateServer_ServedInputSchemas_DescribeTheElementsOfEveryArray` in
`cmd/server` and `make check-surface-quality` (`input-schema-array`) gate it.

## Historical Duplication

ADR-0005 consolidated many standalone meta-tools into broader domain meta-tools.
The visible taxonomy changed, and the intermediate package-level `RegisterMeta`
bridge has now been removed from active runtime registration.

Current baseline for delegated meta ownership:

| Metric                                                                           | Count |
| -------------------------------------------------------------------------------- | ----: |
| Package-level `RegisterMeta` definitions under `internal/tools/*`                |     0 |
| Delegated `RegisterMeta` calls referenced from `internal/tools/register_meta.go` |     0 |
| Apparent legacy `RegisterMeta` definitions requiring verification                |     0 |

Historical group names and the surface that absorbed them. The left column is
written without its `gitlab_` prefix on purpose: none of these is a registered
tool name today, so a client that calls one gets `unknown tool` — only the name
in the right column exists.

| Historical group name | Current visible surface |
| --------------------- | ----------------------- |
| `feature_flag`        | `gitlab_feature_flags`  |
| `ff_user_list`        | `gitlab_feature_flags`  |
| `registry`            | `gitlab_package`        |
| `registry_protection` | `gitlab_package`        |
| `access_request`      | `gitlab_access`         |
| `project_snippet`     | `gitlab_snippet`        |

Package-level `RegisterMeta` functions are now treated as audit violations.
Former delegated groups such as `gitlab_search`, `gitlab_runner`,
`gitlab_orbit` are catalog-backed groups.

## Import Layering Rules

- Domain packages under `internal/tools/{domain}` may import `internal/toolutil`.
- `internal/toolutil` must not import domain packages.
- `internal/tools` may import domain packages to wire registration.
- `internal/tools/actioncatalog` may import `internal/toolutil` for route metadata.
- `internal/tools/dynamic` may import `internal/tools/actioncatalog` and `internal/toolutil`, but must not depend on visible individual MCP tools.
- `cmd/server` is the composition root for selecting and filtering the active surface.

## Catalog Metadata Guidance

The canonical catalog should stay compact and executable first. Specs must carry
the stable action ID, typed input/output schemas, read-only and destructive
flags, schema resource links, icons, markdown formatter metadata, individual
tool compatibility metadata, aliases, tags, usage hints, related actions, and
parameter guidance. Dynamic search derives most discovery signals from that
source: canonical ID words, domain and action names, required params, schema
properties, enum values, aliases, tags, usage hints, and related actions.

Add hand-authored dynamic aliases, tags, usage hints, or related actions only when there is evidence of model confusion. Evidence can come from the deterministic dynamic search corpus, provider traces, targeted model-backed evaluations, or a real user prompt that mapped to the wrong action. Keep additions narrow to the confused family and prefer terms that disambiguate competing routes instead of generic keywords that would match many actions.

Use the alias and discovery audits in `internal/tools/dynamic` after metadata changes. If a registry is already built, call `AuditRegistryDiscoveryTerms`; use `AuditCatalogDiscoveryTerms` when only a catalog is available. A dense action family should either be discoverable from schemas and route names or have compact targeted guidance.

## ActionSpec Authoring Pattern

Domain-local specs should wrap the same typed route constructors used by the
catalog and individual metadata projections. The constructor call site stays
familiar, and optional catalog metadata is added with `ActionRoute` copy helpers
before the route is passed to `toolutil.NewActionSpec`.

```go
func ProjectSpecs(client *gitlabclient.Client, _ bool) []toolutil.ActionSpec {
  listRoute := toolutil.RouteAction(client, projects.List).
    WithAliases("project search").
    WithTags("project").
    WithUsage("Use to list or search projects; use project.get when one project is known.").
    WithRelatedActions("project.get").
    WithParameterGuidance(map[string]toolutil.ParameterGuidance{
      "search": {SemanticRole: "project_search_query"},
    })

  return []toolutil.ActionSpec{
    toolutil.NewActionSpec("list", listRoute, toolutil.ActionSpecOptions{
      ReadOnly:       true,
      Idempotent:     true,
      OpenWorld:      true,
      OwnerPackage:   "projects",
      IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_project_list"},
    }),
  }
}
```

The helpers return copies, so callers can safely reuse base routes without
sharing mutable schema, guidance, alias, tag, or related-action slices. When a
spec wraps a route, route-local aliases, tags, usage, related actions, and
parameter guidance become defaults; explicit `ActionSpecOptions` values may add
or override the metadata for that spec.

### Content kind

The annotation a result's text is served with is decided by the action's
content kind, never by its formatter: `toolutil.FinishToolResult`, the tail
every dispatcher applies, sets every text block to
`toolutil.AnnotationsForContentKind(route.ContentKind)`. The kind is derived,
not declared. `actioncatalog.ActionsFromSpecs` resolves it once per action
through `toolutil.ResolveContentKind`, for the action and the route the meta,
dynamic and individual dispatchers annotate from, and
`toolutil.RegisterSurfaceToolFromSpec` does the same for the standalone
utilities the meta and individual surfaces register from their specs:

| What the action does                                                   | Kind     | Preset          | Priority |
| ---------------------------------------------------------------------- | -------- | --------------- | -------: |
| Anything that is not read-only, whatever it answers with               | `mutate` | `ContentMutate` |      0.8 |
| A read whose output is a collection envelope or has a pagination block | `list`   | `ContentList`   |      0.4 |
| Any other read, a text blob such as a job trace or a raw file included | `detail` | `ContentDetail` |      0.6 |

A collection envelope is the shape R-PAGE recognizes, one list of objects and
nothing beside it but the hints and pagination blocks, and both read it
through `toolutil.CollectionShapeOf` so the two rules cannot read an envelope
differently. The pagination block is the one place the derivation reads more
than R-PAGE: R-PAGE asks who owes a caller a block, and a type already
publishing one owes nothing, while here the block says by itself that the
result is one page of a list. `project.list` carries its projects in two
alternative lists, so it is no envelope, and it is still a list.

`ActionSpecOptions.ContentKind` is the override, for the case the shape cannot
show: a list published beside an echo of the scope it was asked for, or a
count, or two lists side by side, with no pagination block. Four actions
declare one (`admin.bulk_import_entity_failures`,
`repository.list_submodules`, `runner.controller_scope_list`,
`security_scan_profile.list_project_statuses`), and validation admits only
`list`, `detail` and `mutate`. A declaration that agrees with the derivation
answers nothing, and
`TestCollectedActionSpecs_ContentKindDeclarations_OverrideTheDerivation`
refuses it, on the collected specs, the `gitlab_server` group's and the
standalone utilities'. R-PAGE reads envelopes only, so it asks nothing about a
declared list: no check holds one that GitLab pages to a pagination block.
`TestBuildActionCatalog_EveryAction_ResolvesToListDetailOrMutate` holds every
action of both Ultimate catalogs, with the standalone actions, to one of the
three kinds: a write to `mutate`, a collection read to `list`, and a read that
takes a page and publishes one list of objects to `list` as well, which is
what makes a new list of that shape declare the override. A new action is
therefore never served the `ContentAssistant` default (0.7) that an empty kind
maps to. That default is what every action but five packages' got until issue
1168, which is why the presets the output format reference documents were
never sent.

### Cross-links

`RelatedActions` carries **canonical action IDs**, never individual tool names.
Both resolve for `gitlab_execute_action`, because an individual tool name is
registered as an alias of its action, and only the canonical ID is published by
the discovery tools this field reaches a model through, so a tool name written
here is a cross-link a model can follow once and can never look up.
`cmd/audit_action_ids` reports one as a finding and names the canonical ID
beside it; an alias spelled inside a `Usage` line or a description is prose and
is reported apart, since naming an alias can be the substance of the sentence.

Write the list against the whole catalog and do not try to gate it by tier.
What one session is shown is narrowed for it at registration:
`Registry.publishedRelatedActions` in `internal/tools/dynamic` drops a
cross-link this session cannot run and cannot be told anything useful about,
which is an action `--exclude-tools` removed or one no catalog of this tree
carries, and keeps one a filter withheld, the licensing tier included since
issue 956, because asking for that one is answered with the narrowing rather
than with `unknown action`. A cross-link that resolves is published under its
canonical ID whatever spelling it was written in.

The same demand holds for every sentence a model reads, not only the fields
that carry IDs: a hint, the message of an error a handler returns, a refusal,
the next steps of a result, a `Usage` line, parameter guidance (`ValueSource`,
`CommonConfusions`) and a field's description, a `jsonschema` tag or a schema
map's `description` entry, all name an action by its canonical ID. Each is
served on every surface, and a tool name is right on one of three. The ID
is the one form every surface's call can be derived from, and two of them
derive it before the model reads it (issue 1325): the meta and individual
dispatchers rewrite the next steps of a result into their own call
(`toolutil.WithResolvedNextSteps`), and a meta tool's description keeps the
IDs its usage and parameter guidance name and says on its header how one is
called there, which `TestMetaToolDescriptions_GuidanceIDs_AreCalledAsTheHeaderSays`
holds to the catalog.
`cmd/audit_action_ids` reads them, and lets `internal/tools/dynamic` alone
name a tool, its own two, since only the two tools of the dynamic surface
return its text. A domain action's individual tool `Description` keeps its
tool names in its `See also:` clause alone, the one part `gitlab://tools`
rewrites into each surface's names when it serves that description on the
dynamic and meta surfaces, and the rest of it is read like a `Usage` line.
A standalone surface tool's keeps none: the guided flows and project discovery are registered on meta and
individual alike and served as their `Usage` on dynamic, so each writes its
one text as its `Usage` and its `Description` both
(`actioncatalog.SurfaceToolSpec` carries the two apart), and names actions by
canonical ID, its `See also:` clause included. What the rule does not read is
listed with it in
[cmd-utilities.md](cmd-utilities.md#the-rule-over-served-prose): the
operation label a `WrapErr*` or `ErrRequired*` call prefixes an error with,
which is sometimes spelled as a tool name, a value a format reports, a bare
meta action name (`Use action 'list'`), and `internal/prompts` and
`internal/resources`, which are outside its load.

## When Adding A GitLab Action

1. Add or update the typed handler in the appropriate domain package.
2. Add an `ActionSpec` in the owning domain package or central aggregation builder with the exact individual tool name and title when the individual surface should expose it.
3. Ensure the source-defined builder is present in `action_specs_manifest_gen.go` by running `make gen-action-catalog-manifest` or `go run ./cmd/gen_action_catalog_manifest/`.
4. Keep destructive classification on route/spec metadata, not in dynamic-only code.
5. Add dynamic search tags or aliases only when natural language discovery is weak and there is evidence from tests, traces, evaluations, or user prompts.
6. Update tests, generated docs, and tool manifest expectations as required.

## ActionSpec Guardrails

The migration is enforced by source-level tests and audits:

- `TestActionSpecCoverage_AllCatalogRoutesClassified` builds the GitLab.com
  Enterprise dynamic catalog and fails if any catalog action is not spec-backed.
- `TestCollectedActionSpecs_ProjectIntoActionCatalog` builds the catalog for
  CE, self-managed Enterprise, and GitLab.com Enterprise, then checks spec
  action routes, destructive flags, schemas, read-only projection, and
  individual-tool metadata.
- `TestCollectedActionSpecs_KnownGuidancePreserved` locks the parameter guidance
  for historically ambiguous actions such as merge request creation, issue
  links, epic issue assignment, CI job token scope removal, and deploy token
  deletion.
- `TestCollectedActionSpecs_DeclareCatalogOwnership` requires every collected
  catalog group to declare an owner and every action owner to resolve to the
  central `tools` package or a real `internal/tools/*` package.
- `TestIndividualToolProjection_RepresentativeDomainParity` pilots the
  `ActionSpec`-to-`mcp.Tool` projection adapter against registered individual
  tools for project, issue, merge request, job, and group domains.
- `TestIndividualToolProjection_GoldenSnapshotParity` compares projected
  individual metadata against `internal/tools/testdata/tools_individual.json`
  and fails on unexpected schema or annotation drift.
- `TestIndividualToolMetadata_SourceRegistrationUsesActionSpecProjection` scans
  `internal/tools/*/register.go` and fails if manual `&mcp.Tool{...}` metadata
  returns outside documented standalone surfaces.
- `TestIndividualToolMetadata_CatalogBackedCoverage` verifies every
  catalog-backed spec points to a registered individual tool and every
  registered individual tool without ActionSpec metadata is an explicit
  standalone exception.
- `cmd/audit_catalog_first` writes `dist/action-spec-coverage.json` with
  source-discovered surface classifications for domain coverage sweeps and
  fails when `action_specs_manifest_gen.go` is stale.
- `make check-action-catalog-manifest` verifies the generated ActionSpec group
  builder manifest without writing files.
- `TestActionCatalog_BaselineCountsDoNotRegress` keeps CE, Enterprise, and
  GitLab.com Enterprise catalog action counts stable.
- `TestBuildActionCatalog_EveryAction_ResolvesToListDetailOrMutate` and
  `TestCollectedActionSpecs_ContentKindDeclarations_OverrideTheDerivation` hold
  every action's content kind to what it does and every declared kind to an
  override ([Content kind](#content-kind)).
- `make audit-dynamic-aliases` and
  `go run ./cmd/audit_surface_quality/` (with `-view=metadata` or `-view=output`
  for individual checks) are the post-metadata-change surface audits.

## Useful Checks

```bash
go run ./cmd/gen_action_catalog_manifest/ --check
rg -n "func RegisterMeta\(" internal/tools --glob '*.go'
rg -n "\*gitlab\.Client" internal/tools -g 'register.go'
rg -n "BuildActionCatalog\(|RegisterMetaCatalog\(|actioncatalog\.|internal/tools/actioncatalog|internal/tools/dynamic" --glob '*.go' cmd internal
```

Use these checks after adding or moving catalog builders, changing registration
paths, or tightening legacy registration audits.
