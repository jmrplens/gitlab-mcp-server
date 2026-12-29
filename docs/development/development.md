# Development Guide

> **Diátaxis type**: How-to
> **Audience**: 🔧 Developers, contributors
> **Prerequisites**: Go 1.27+, Node.js 24.18+, GitLab instance with PAT, Git, Make

---

## Prerequisites

- **Go 1.27+** ([download](https://go.dev/dl/))
- **Node.js 24.18+ with Corepack** for the documentation site and MCP Inspector. The site uses `pnpm@12.31.0` (the `packageManager` field in `site/package.json` is authoritative); keep pnpm configuration in `site/pnpm-workspace.yaml` rather than the `pnpm` field in `package.json`.
- **GitLab instance** with Personal Access Token (`api` scope)
- **Git** for version control
- **Make** for build automation (optional but recommended)

## Project Structure

> See [cmd-utilities.md](cmd-utilities.md) for the full CLI reference of every `cmd/` binary (flags, usage, Make targets).

```text
gitlab-mcp-server/
├── cmd/
│   ├── server/                  # MCP server entry point
│   │   ├── main.go              # Signal handling, transport selection
│   │   └── main_test.go         # Server startup and HTTP handler tests
│   ├── audit_1to1/              # Consolidated 1:1 SDK↔API parity audit (-scope structs|actions|metadata|enums|sdk)
│   ├── audit_action_ids/        # Every action ID the server publishes to a model is one the catalog has, and its served prose names no tool
│   ├── audit_catalog_first/     # ActionSpec catalog coverage inventory
│   ├── audit_dead_consts/       # Every unexported constant is one something reads, which unused cannot say inside a const group
│   ├── audit_discovery_completeness/ # Discovery metadata audit with cluster-aware severity (META-001)
│   ├── audit_doc_tool_names/    # Every gitlab_* name and every domain.action ID the docs mention is one the server serves
│   ├── audit_dynamic_aliases/   # Dynamic alias collision governance
│   ├── audit_e2e_coverage/      # What the e2e suite dispatched, the catalog actions it never reached, and the push-time gate over the typed action ids
│   ├── audit_edition_tier/      # Doc-grounded Free/Premium/Ultimate tier audit
│   ├── audit_gateway_chars/     # Served text carries no character a gateway validator rejects
│   ├── audit_install_buttons/   # One-click install buttons decode to one configuration per command
│   ├── audit_metrics/           # MCP tool/resource/prompt metrics summary (+ -site-stats)
│   ├── audit_readonly_graphql/  # No ReadOnly action can reach a GraphQL mutation
│   ├── audit_sdk_context/       # Every client-go call hands the SDK the caller's context (gl.WithContext)
│   ├── audit_supply_chain/      # Release-configuration invariants (pinned actions, locked release jobs, ...)
│   ├── audit_tenancy/           # The tenant policy register held to the code; -compare-binaries proves a move changed no code
│   ├── audit_surface_quality/   # Surface quality audit (-view metadata|output|all)
│   ├── audit_test_goroutines/   # testing.T aborts made off the test goroutine
│   ├── audit_test_names/        # Test function naming compliance (+ -check-files for test-file names)
│   ├── audit_test_subtests/     # Case loops that assert without a t.Run subtest (+ -fix)
│   ├── audit_test_closed_servers/ # httptest servers closed while their address is still used
│   ├── audit_tokens/            # Token overhead audit (+ --compare-schemas sizing spike, -footprint)
│   ├── bench_resources/         # Measures what the server costs to run; draws the published charts
│   ├── format_md_tables/        # Normalizes Markdown pipe tables
│   ├── gen_action_catalog_manifest/ # Generates ActionSpec manifest
│   ├── gen_brand/               # Emits every vector brand asset from one parametric geometry
│   ├── gen_icon_webp/           # Light/dark WebP icon fallbacks (maintainer-only)
│   ├── gen_lhm_manifest/        # Generates the LobeHub manifest capability arrays
│   ├── gen_llms/                # Generates llms.txt and llms-full.txt
│   ├── gen_model_corpus/        # Renders the model evaluation corpus breadth ledger
│   ├── gen_model_results/       # Folds a model evaluation run's shards into the published record
│   ├── gen_testing_docs/        # Regenerates testing.md managed sections
│   ├── gen_tool_reference/      # Writes the site's per-domain tool reference from the catalog and domains.json
│   ├── godoc_tool/              # Go doc auditor + fixer (audit/fix subcommands); make check-godocs gates package comments and exported symbols
│   └── internal/                # Shared helpers for the commands above (actionids, apidocs, auditshared, docgen, mcpsurface)
├── internal/
│   ├── config/                  # Environment variable loading and validation
│   ├── gitlab/                  # GitLab API client wrapper with TLS support
│   ├── completions/             # Autocomplete handler for 18 argument names
│   ├── progress/                # Progress notification tracker
│   ├── elicitation/             # Interactive user input client
│   ├── toolutil/                # Shared tool utilities (errors, pagination, markdown, logging)
│   ├── testutil/                # Shared test helpers (NewTestClient, RespondJSON); netfixture/ for an address nothing answers
│   ├── tools/                   # Tool orchestration layer + 206 sub-packages (163 with action_specs.go)
│   │   ├── register.go          # RegisterAll() — catalog-backed individual tool projection
│   │   ├── register_meta.go     # RegisterMetaStandaloneTools() — the standalone surfaces; catalog groups come from RegisterMetaCatalog
│   │   ├── meta_tool.go         # Route wrappers (wrapAction, wrapVoidAction, routeAction), local aliases of the toolutil route types, and the meta parameter-schema mode (SetMetaParamSchema); AddMetaTool/AddReadOnlyMetaTool live in toolutil/meta_tool.go
│   │   ├── markdown.go          # markdownForResult delegator to toolutil.MarkdownForResult
│   │   ├── branches/            # Branch management tools (example sub-package)
│   │   ├── issues/              # Issue CRUD tools
│   │   ├── mergerequests/       # MR lifecycle tools
│   │   └── ...                  # 206 sub-packages (207 packages with the root)
│   ├── resources/               # 45 MCP resource handlers
│   └── prompts/                 # 37 MCP prompt handlers
├── test/e2e/                    # End-to-end integration tests (gitlab/ + internal/ + infra)
├── docs/                        # Contributor documentation: development/ (this directory) and a README pointing at the site (ADR-0025)
├── site/                        # The documentation site (Astro Starlight): user pages under src/content/docs/, Spanish twins under es/
├── plan/                        # Untracked working area: ignored by git, never committed
├── VERSION                      # Single source of truth for project version
├── Makefile                     # Build automation
└── .env                         # Local secrets (gitignored)
```

Meta-tool counts are additive: 34 base tools, 43 at Premium and 54 at Ultimate, on self-managed GitLab and GitLab.com alike, since `gitlab_orbit` is served on both with different actions: GitLab.com's eighteen, and the three administrator writes on a self-managed instance.

## Architecture

```mermaid
graph TD
    MAIN[cmd/server/main.go] -->|loads| CFG[config.Load]
    MAIN -->|creates| GL[gitlab.NewClient]
    MAIN -->|creates| SRV[mcp.NewServer]
    MAIN -->|selects surface| SURFACE{GITLAB_MCP_TOOL_SURFACE}
    SPECS[CollectActionSpecs<br/>domain ActionSpecs] --> CATALOG[BuildActionCatalog]
    MAIN -->|builds| CATALOG
    CATALOG --> IND[individual projection<br/>tools.RegisterAll]
    CATALOG --> META[meta projection<br/>tools.RegisterMetaCatalog]
    CATALOG --> DYN[dynamic projection<br/>dynamic.RegisterCatalogFindExecuteTools]
    STANDALONE[StandaloneSurfaceToolSpecs<br/>project discovery + interactive flows] -.->|dynamic route injection| DYN
    SURFACE -->|individual| IND
    SURFACE -->|meta| META
    SURFACE -->|dynamic| DYN
    IND --> PROJECTION[Catalog-backed ActionRoute handlers]
    META --> PROJECTION
    DYN --> PROJECTION
    MAIN -->|registers standalone| STANDALONE
    MAIN -->|registers| RES[resources.Register]
    MAIN -->|registers| PROMPTS[prompts.Register]
    MAIN -->|setup| COMP[completions]
    SRV -->|runs| STDIO[StdioTransport]
    SRV -->|runs| HTTP[StreamableHTTPHandler]
    PROJECTION --> GL
    PROJECTION --> PROG[progress]
    STANDALONE --> ELIC[elicitation]
    ELIC --> GL
    RES --> GL
    PROMPTS --> GL
```

1. **Config** loads settings from environment variables, then `GITLAB_MCP_ENV_FILE`, then `~/.gitlab-mcp-server.env`; the repository's own `.env` is for the Makefile targets, not for the server
2. **GitLab Client** wraps the official `gitlab.com/gitlab-org/api/client-go/v3`
3. **Tools** are projected from domain-local `ActionSpecs` through the canonical action catalog
4. **Meta-tools** group catalog actions into 34 base tools, 43 at Premium and 54 at Ultimate on either instance class (via ADR-0005)
5. **Resources** register read-only data via `AddResource()` / `AddResourceTemplate()`
6. **Prompts** register AI-optimized interactions via `AddPrompt()`
7. **Capabilities** provide completions, progress, elicitation, and resource subscriptions
8. **Server** runs over stdio (default) or HTTP (`--http`, or `--transport auto`, which serves HTTP only when stdin is `/dev/null`)

See [Internal Architecture](architecture.md) for the packages, the path a call takes and the handler patterns; the [site's Architecture page](https://docs.jmrp.io/gitlab-mcp-server/architecture/) describes it from the outside.

## Version Management

The project version is defined in the `VERSION` file at the repository root.

**Major-version policy**: the server's major tracks the major of
`gitlab.com/gitlab-org/api/client-go`, the GitLab API client it is built on.
When client-go releases v3 (which drops its deprecated fields), this project
moves to v3 in the same dependency bump — that release also removes the
deprecated compatibility fields kept during the v2 cycle (e.g. the flat
copies in the dual-shape group Datadog output). All other dependency updates
ship as minor or patch releases.

```text
VERSION                  # Contains e.g. "2.7.5" — no "v" prefix, no trailing newline
  ├─ Makefile            # Reads VERSION → passes via -ldflags to go build
  ├─ release.yml         # Holds the tag (or the rehearsal input) to VERSION before anything is built
  ├─ .goreleaser.yml     # Stamps {{.Version}} from the tag (or VERSION on a snapshot) via -X main.version
  └─ binary              # Receives version at build time via -X main.version
```

```bash
make version                          # Print version from VERSION file
./dist/gitlab-mcp-server.exe --version    # Print from compiled binary
```

## Building

### Local build

```bash
make build
# Output: dist/gitlab-mcp-server.exe (Windows) or dist/gitlab-mcp-server (Linux)
```

Manual build:

```bash
go build -ldflags="-X main.version=$(cat VERSION) -X main.commit=$(git rev-parse --short HEAD)" -o dist/gitlab-mcp-server ./cmd/server
```

### Cross-compilation

```bash
make build-all
# Produces: linux-amd64, linux-arm64, windows-amd64, windows-arm64, darwin-amd64, darwin-arm64
```

### Docker

#### Build image from source

```bash
make docker-build

# Or with explicit version
docker build \
  --build-arg VERSION=$(cat VERSION) \
  --build-arg COMMIT=$(git rev-parse --short HEAD) \
  -t gitlab-mcp-server .
```

#### Run locally

```bash
make docker-run
# or, for self-managed GitLab:
make docker-run GITLAB_URL=https://gitlab.example.com
```

#### Development with live builds

Use the build override to compile from source inside Docker Compose instead of pulling the pre-built image:

```bash
docker compose -f docker-compose.yml -f docker-compose.build.yml up -d
```

#### Publish to Container Registry

Publish via Makefile or manually:

```bash
# Via Makefile (DOCKER_REGISTRY is required; it builds and pushes VERSION and latest)
make docker-push DOCKER_REGISTRY=ghcr.io/jmrplens/gitlab-mcp-server

# Or manually
docker login ghcr.io -u "$GITHUB_USER" --password-stdin <<< "$GITHUB_TOKEN"
docker push "ghcr.io/jmrplens/gitlab-mcp-server:$(cat VERSION)"
docker push ghcr.io/jmrplens/gitlab-mcp-server:latest
```

## Testing

### Unit Tests

Unit tests live alongside the code in each sub-package. They use `net/http/httptest` to simulate GitLab API responses — **no real GitLab instance needed**.

```bash
make test            # Standard tests with coverage
make test-race       # Tests with race detector (RACE_TIMEOUT=60m per package; the suite takes the better part of an hour)
make coverage-conditions PKG=./internal/foo   # gobco: boolean conditions never evaluated both ways (each is a missing case)
make coverage-conditions-tree CONDITIONS_PARALLEL=3   # gobco over every package of cmd/ and internal/, and the total (hours)
make coverage-mutants PKG=./internal/foo      # gremlins: mutation testing; Lived 0 and Not covered 0 is the gate on a changed package
go test ./internal/... -count=1      # Run all unit tests (199 packages)
go test ./internal/tools/branches/ -count=1 -v  # Run one domain verbose
go test ./internal/tools/ -run TestBranch -count=1    # Run specific tests
```

#### Test pattern (sub-package style)

Each sub-package has its own `*_test.go` with table-driven tests. A case of `internal/tools/branches/branches_test.go`:

```go
func TestCreate_Success(t *testing.T) {
    mux := http.NewServeMux()
    mux.HandleFunc("/api/v4/projects/1/repository/branches", func(w http.ResponseWriter, r *http.Request) {
        testutil.RespondJSON(w, http.StatusCreated, `{"name":"feature-x","commit":{"id":"abc123"}}`)
    })
    client := testutil.NewTestClient(t, mux) // the httptest server is closed by t.Cleanup

    out, err := Create(context.Background(), client, CreateInput{
        ProjectID:  "1",
        BranchName: "feature-x",
        Ref:        "main",
    })
    if err != nil {
        t.Fatalf("unexpected error: %v", err)
    }
    if out.Name != "feature-x" {
        t.Errorf("Name = %q, want %q", out.Name, "feature-x")
    }
}
```

#### Shared helpers (`internal/testutil/`)

| Helper                                 | Purpose                                                                                        |
| -------------------------------------- | ---------------------------------------------------------------------------------------------- |
| `testutil.NewTestClient(t, handler)`   | Creates a GitLab client against an httptest server backed by `handler`, closed via `t.Cleanup` |
| `testutil.RespondJSON(w, code, body)`  | Writes JSON response with status code                                                          |
| `testutil.RespondJSONWithPagination()` | Writes JSON response with pagination headers                                                   |

### End-to-End Tests

E2E tests drive the real `cmd/server` binary over stdio against a real GitLab instance (build tag `e2e`):

```bash
make test-e2e
# or: go test -v -tags e2e -p 1 -timeout 2700s ./test/e2e/gitlab/...

# Compile-only check (no GitLab instance needed)
go test -tags e2e -c -o NUL ./test/e2e/gitlab/...       # Windows
go test -tags e2e -c -o /dev/null ./test/e2e/gitlab/...  # Linux
```

#### Docker Mode (Ephemeral GitLab)

Run the full E2E suite against an ephemeral GitLab CE container. Requires Docker and the memory for it: the GitLab container peaks at about 7.5 GiB in a complete CE run and 10 GiB in an EE one and is capped at 12 GiB, and the runner and the fixture services need memory beside it. This mode also enables pipeline/job tests that need a CI runner.

```bash
make test-e2e-docker
```

This single command handles the full lifecycle: start GitLab CE container, wait for readiness, create test user/token, register CI runner, run tests, and tear down.

For manual step-by-step execution, see [Docker Mode](../../test/e2e/README.md#docker-mode) in the E2E README.

#### E2E Prerequisites

```env
GITLAB_URL=https://gitlab.example.com
GITLAB_TOKEN=glpat-your-token
GITLAB_MCP_SKIP_TLS_VERIFY=true
```

#### E2E Test Structure

| Path                         | Description                                                                                             |
| ---------------------------- | ------------------------------------------------------------------------------------------------------- |
| `test/e2e/internal/harness/` | Starts the real binary over stdio, runs each scenario on all three surfaces, records what it dispatched |
| `test/e2e/internal/fixture/` | Self-contained GitLab resource builders, each cleaning up after itself                                  |
| `test/e2e/gitlab/common/`    | Scenarios any instance serves, run on CE, on EE without a license and on licensed EE alike              |
| `test/e2e/gitlab/ce/`        | What holds only on an unlicensed instance                                                               |
| `test/e2e/gitlab/eebuild/`   | What any Enterprise Edition build has and Community Edition has not, licensed or not                    |
| `test/e2e/gitlab/ee/`        | Premium and Ultimate scenarios                                                                          |

## MCP Inspector

The [MCP Inspector](https://modelcontextprotocol.io/docs/reference/tools/inspector) provides a web UI for interactively testing MCP tools, resources, and prompts against a running server.

```bash
make inspector       # Compile fresh binary to /tmp, launch Inspector via stdio
make inspector-stop  # Stop Inspector processes and clean up temp binary
```

This compiles the server to a temporary binary (`/tmp/gitlab-mcp-server-inspector`), reads credentials from `.env`, and launches the Inspector at `http://127.0.0.1:6274/`. The temporary binary is automatically cleaned up on exit.

**Prerequisites**: Node.js >= 22, `.env` file with `GITLAB_TOKEN`. Add `GITLAB_URL` for self-managed instances.

## Linting & Formatting

```bash
make lint         # golangci-lint config, format diff, and run
make fmt          # apply configured Go formatters through golangci-lint
make analyze-fix  # apply supported Go and Markdown fixes
```

## Error Handling in Tool Handlers

All error wrapping functions live in `internal/toolutil/errors.go`. Choose the right function based on this decision tree:

```mermaid
flowchart TD
    start{Is the operation read-only?}
    start -->|list / get / search| wrapErr[WrapErr]
    start -->|create / update / delete| hasHint{Known corrective action?}
    hasHint -->|No| wrapMsg[WrapErrWithMessage]
    hasHint -->|Yes| statusHint{Hint applies to one HTTP status?}
    statusHint -->|Yes| wrapStatus[WrapErrWithStatusHint]
    statusHint -->|No| checkStatus[Check IsHTTPStatus]
    checkStatus --> wrapHint[WrapErrWithHint]
```

### Quick reference

| Function                | When to use                                                        | Includes GitLab detail | Includes hint             |
| ----------------------- | ------------------------------------------------------------------ | ---------------------- | ------------------------- |
| `WrapErr`               | Read-only operations                                               | No                     | No                        |
| `WrapErrWithMessage`    | Mutating operations (default)                                      | Yes                    | No                        |
| `WrapErrWithHint`       | Specific error with known fix                                      | Yes                    | Yes                       |
| `WrapErrWithStatusHint` | Status-specific hint (combines `IsHTTPStatus` + `WrapErrWithHint`) | Yes                    | Yes (for matching status) |

### Pattern: Status-specific hints

```go
if toolutil.IsHTTPStatus(err, 409) {
    return Output{}, toolutil.WrapErrWithHint("labelCreate", err,
        "label with this name already exists, use project.label_update to modify it")
}
return Output{}, toolutil.WrapErrWithMessage("labelCreate", err)
```

### Pattern: Single-status hint (shorthand)

```go
// Equivalent to the above but in a single call — returns WrapErrWithMessage for non-409 errors
return Output{}, toolutil.WrapErrWithStatusHint("labelCreate", err, 409,
    "label with this name already exists, use project.label_update to modify it")
```

A hint names an action by its canonical ID, never by a tool name, and so does every other sentence a handler hands a model: the message of an error it returns, a refusal, a next step, a spec's `Usage` line and parameter guidance, and a field's description, in a `jsonschema` tag or a schema map's `description` entry. A tool name is right for one surface of three, and `make check-action-ids` fails on one. The rule's limits are [stated with it](cmd-utilities.md#the-rule-over-served-prose): it does not read the operation label a `WrapErr*` or `ErrRequired*` call prefixes an error with, a value a format reports, a bare meta action name (`Use action 'list'`), or `internal/prompts` and `internal/resources`, so this gate does not hold a sentence written in one of those places (the review prompt's action IDs are held by a test of their own).

### Helpers

- `IsHTTPStatus(err, code)` — checks if the error chain contains a `gl.ErrorResponse` with the given HTTP status
- `IsPermissionRefusal(err)`: reports whether GitLab refused a permission the way it does at the routes that answer one with 401: a REST 401 or 403 whose body carries no RFC 6750 error code and does not refuse the account itself (a blocked or deactivated account, for one). Key a hint that names a role, a license or an owner on it rather than on a status, so it is shown on the 401 and never after GitLab said the token itself was refused
- `ContainsAny(err, substrs...)` — checks if `err.Error()` contains any of the given substrings
- `ExtractGitLabMessage(err)` — extracts the specific message from `gl.ErrorResponse.Message`

See [Error Handling](error-handling.md) for the full architecture, and the [site's error handling page](https://docs.jmrp.io/gitlab-mcp-server/operations/error-handling/) for what a user reads.

## Adding a New Tool

With the catalog-first modular sub-package architecture:

1. **Create sub-package**: `internal/tools/{domain}/`
2. **Create handler file**: `{domain}.go` with typed input/output structs (no domain prefix — package provides namespace)
3. **Create test file**: `{domain}_test.go` with table-driven tests using `testutil.NewTestClient`
4. **Create ActionSpecs**: define `ActionSpecs(client, ...)` or update the owning aggregation builder with typed `ActionRoute` constructors and individual projection metadata
5. **Create markdown formatters**: register output formatters from the sub-package with `toolutil.RegisterMarkdown` or `toolutil.RegisterMarkdownResult`
6. **Regenerate catalog manifest**: run `make gen-action-catalog-manifest` when the source-defined builder set changes, then run `make check-action-catalog-manifest`
7. **Regenerate the tool reference**: run `make gen-tool-reference`, which writes the site's per-domain tool reference from the catalog; a new catalog group needs its overview and sample questions in `cmd/gen_tool_reference/domains.json` first

Meta-tools and the dynamic toolset share the canonical action catalog built by `internal/tools/action_catalog.go`.
When adding a normal GitLab operation, define the route once inside the owning `ActionSpec` with typed `ActionRoute` constructors (`RouteAction`, `DestructiveAction`, `RouteActionWithRequest`, and void variants). The same catalog entry then powers the individual tool projection, visible meta-tool action, `gitlab_find_action`, `gitlab_execute_action`, the `gitlab://tools` manifest, generated LLM files, and audit commands. Do not create package-local `RegisterTools` functions or dynamic-only copies of ordinary GitLab actions.

See [Tool Surfaces And Canonical Action Core](tool-surfaces-and-action-core.md) for the ownership rules across individual tools, meta-tools, dynamic mode, and the canonical action catalog.

### Orbit live-test fixtures

The `orbitlive` build-tagged live tests in `test/e2e/orbit/live_test.go` exercise the real `https://gitlab.com/api/v4/orbit/*` endpoints. They expect two projects in the configured namespace (`kg-fixtures` and `security-fixtures`) with a specific shape, plus optional mirror data. The reproduction script, the expected fixture layout, and the indexer caveat (transient `error` state) are documented in [Orbit Live Test Fixtures](orbit-fixtures.md).

To run the full flow against GitLab.com — token validation, idempotent fixture provisioning, indexer catch-up wait, then the four live test suites (41 subtests) — use the orchestrated target:

```bash
# Add a Personal Access Token (api scope) to .env first
echo 'GITLAB_COM_TOKEN=glpat-...' >> .env

# Provision fixtures in your own namespace and run the live tests
make test-e2e-gitlab-com ORBIT_FIXTURES_NAMESPACE=acme-research

# When fixtures are already provisioned, skip setup and run only the tests
GITLAB_COM_TOKEN=glpat-... \
  go test -tags orbitlive -count=1 -v -timeout 300s ./test/e2e/orbit/
```

`make test-e2e-gitlab-com` chains four sub-targets: `orbit-ensure-token` (validates `GITLAB_COM_TOKEN` is exported), `orbit-setup-fixtures` (runs `go run ./cmd/orbit_fixtures/ setup`), `orbit-wait-indexer` (runs its `wait-indexer`, which polls the `indexing` field of GraphQL `Group.orbit` until it is `READY` with no project left out; `/api/v4/orbit/graph_status`, which it polled before, was removed on 2026-10-28), and `orbit-run-live-tests` (runs `go test -tags orbitlive ...`). Each sub-target is independently runnable.

### Example: Adding a tools sub-package

Each new file opens with the copyright and license header and a blank line, which `make check-file-headers` requires and `make fix-file-headers` writes ([Copyright and License Headers](file-headers.md)).

In `internal/tools/branches/branches.go`:

```go
// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package branches

type CreateInput struct {
    ProjectID  toolutil.StringOrInt `json:"project_id"  jsonschema:"Project ID or URL-encoded path,required"`
    BranchName string               `json:"branch_name" jsonschema:"New branch name,required"`
    Ref        string               `json:"ref"         jsonschema:"Branch name, tag, or commit SHA to create from,required"`
}

type Output struct {
    Name   string `json:"name"`
    Commit string `json:"commit"`
    WebURL string `json:"web_url"`
}

func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
    if err := ctx.Err(); err != nil {
        return Output{}, err
    }
    // GitLab API call...
    return Output{}, nil
}
```

In `internal/tools/branches/action_specs.go`:

```go
// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package branches

func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
    route := toolutil.RouteAction(client, Create).
        WithUsage("Use to create a branch from an existing branch, tag, or commit SHA.")

    return []toolutil.ActionSpec{
        toolutil.NewActionSpec("create", route, toolutil.ActionSpecOptions{
            ReadOnly:     false,
            Idempotent:   false,
            OwnerPackage: "branches",
            IndividualTool: toolutil.IndividualToolSpec{
                Name:        "gitlab_branch_create",
                Title:       "Create branch",
                Description: "Create a new branch in a GitLab project.",
            },
        }),
    }
}
```

## Environment Setup

### Local development

1. Clone the repository
2. Create `.env` with your GitLab credentials
3. Run `go mod download`
4. Build: `make build`
5. Run: `dist/gitlab-mcp-server`

### IDE setup (VS Code)

Install the Go extension and add to `.vscode/mcp.json`:

```json
{
  "servers": {
    "gitlab-dev": {
      "type": "stdio",
      "command": "${workspaceFolder}/dist/gitlab-mcp-server.exe",
      "env": {
        "GITLAB_URL": "https://your-gitlab",
        "GITLAB_TOKEN": "glpat-your-token",
        "GITLAB_MCP_SKIP_TLS_VERIFY": "true",
        "GITLAB_MCP_TOOL_SURFACE": "meta"
      }
    }
  }
}
```

## Git Workflow

- **Conventional commits**: `feat:`, `fix:`, `docs:`, `test:`, `refactor:`, `chore:`
- **Feature branches**: `feature/tool-name`, `fix/description`
- **Main branch**: Protected, merge via pull requests

## Dependencies

| Dependency                               | Purpose                                                   |
| ---------------------------------------- | --------------------------------------------------------- |
| `github.com/modelcontextprotocol/go-sdk` | MCP server framework, the protocol's official Go SDK      |
| `gitlab.com/gitlab-org/api/client-go/v3` | GitLab's own Go client, for the REST and GraphQL APIs     |
| `go.opentelemetry.io/otel` and its SDK   | Traces, metrics and logs, exported over OTLP when enabled |
| `github.com/joho/godotenv`               | Loading the dotenv files the server reads                 |

The version of each is the one `go.mod` requires. How a dependency is chosen, obtained and kept current is in [CONTRIBUTING.md](../../CONTRIBUTING.md#dependencies).

## External References

| Resource                       | URL                                                         |
| ------------------------------ | ----------------------------------------------------------- |
| MCP Specification (2026-07-28) | <https://modelcontextprotocol.io/specification/2026-07-28/> |
| MCP Go SDK (pkg.go.dev)        | <https://pkg.go.dev/github.com/modelcontextprotocol/go-sdk> |
| MCP Go SDK Repository          | <https://github.com/modelcontextprotocol/go-sdk>            |
| GitLab REST API v4             | <https://docs.gitlab.com/ee/api/rest/>                      |
| GitLab Go Client (pkg.go.dev)  | <https://pkg.go.dev/gitlab.com/gitlab-org/api/client-go/v3> |
| GitLab Go Client Repository    | <https://gitlab.com/gitlab-org/api/client-go>               |
