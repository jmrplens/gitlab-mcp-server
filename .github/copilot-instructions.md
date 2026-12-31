# gitlab-mcp-server — GitLab MCP Server in Go

## Project Overview

This project implements a **Model Context Protocol (MCP) server** that exposes GitLab operations as MCP tools. It is written in **Go** using the official `github.com/modelcontextprotocol/go-sdk` package and communicates with the **GitLab REST API v4** (primary) and **GraphQL API** (for domains without REST coverage — see ADR-0006).

## Architecture

- **Language**: Go 1.27.5
- **MCP SDK**: `github.com/modelcontextprotocol/go-sdk/mcp` v1.9.1
- **GitLab Client**: `gitlab.com/gitlab-org/api/client-go/v3` v3.81.1 (official client, migrated from deprecated `xanzy/go-gitlab`)
- **Transport**: stdio (primary), HTTP (optional)
- **Cross-platform**: Windows, Linux & macOS, amd64 & arm64

## Project Structure

```text
gitlab-mcp-server/
├── cmd/                    # server + 44 dev utility binaries; see docs/development/cmd-utilities.md for the full reference
│   ├── server/             # MCP server entry point (+ --shutdown, --probe flags)
│   ├── audit_1to1/         # 1:1 SDK↔API parity audit (-scope structs|actions|enums|sdk|paths|grants|required|params|routes; -validate-docs); grants is R-GRANT, the fine-grained table held to the live GitLab record; params is R-PARAM and routes R-ROUTE, every param a reached route declares and every route the record mounts held to what sends it or a declaration
│   ├── audit_catalog_first/        # Catalog-first registration invariants (ADR-0004)
│   ├── audit_discovery_completeness/ # Discovery-metadata quality audit (META-001)
│   ├── audit_doc_tool_names/ # Every `gitlab_*` name the docs mention exists on the surface it claims (make check-doc-tool-names)
│   ├── audit_doc_links/ # Local links and site links of the documentation resolve, anchors included (make check-doc-links)
│   ├── audit_pr_text/ # Em dashes a branch adds; what a pull request description may not carry (make check-em-dash, make check-pr-description)
│   ├── crash_aware_tests/ # The cross-platform unit suite: a Go runtime crash told from a failing test and rerun once
│   ├── audit_dynamic_aliases/ # Dynamic-toolset alias governance
│   ├── audit_e2e_coverage/ # What the e2e suite dispatched, and the catalog actions it never reached (make audit-e2e-coverage, make check-e2e-static)
│   ├── audit_edition_tier/ # Doc-grounded licensing tier vs binary gating
│   ├── audit_gateway_chars/ # Served descriptions/titles vs strict gateway validators (make check-gateway-chars)
│   ├── audit_install_buttons/ # One-click install payloads decode to one configuration per command
│   ├── audit_binary_vulns/ # Every release binary against the vulnerability database at module grain (make check-binary-vulns)
│   ├── audit_image_vulns/ # The image's Alpine packages against Trivy's vulnerability database before the push (make check-image-vulns)
│   ├── reproduce_release/ # Release binaries rebuilt from the tag and compared byte for byte (make check-reproducible, make check-repeatable)
│   ├── release_checks/ # The release's preflight order, checked before anything publishes, and the Linux binaries' ELF loader (make release)
│   ├── release_packages/ # The .mcpb bundles, their per-OS manifests, and the packages server.json declares (make mcpb, make check-server-json-packages)
│   ├── audit_plugin_manifests/ # Plugin manifests against the schemas they declare (make check-openplugin)
│   ├── audit_site_headers/ # The documentation site's security headers, judged after each deploy (make check-site-headers)
│   ├── audit_dco/          # Every commit of a pull request signed off by its author, the Developer Certificate of Origin (make check-dco)
│   ├── audit_file_headers/ # Every source file opens with the copyright and license header; -fix writes it (make check-file-headers, make fix-file-headers)
│   ├── audit_surface_quality/ # MCP surface metadata + output quality (-view; was audit_tools + audit_output)
│   ├── audit_supply_chain/ # Release-configuration invariants (SHA-pinned uses:, Dependabot cooldowns, SECURITY.md, installers)
│   ├── audit_tokens/       # Token overhead; -footprint, --compare-schemas (was audit_meta_schema); cl100k_base tokenizer (tokens.go)
│   ├── audit_metrics/      # MCP tool/resource/prompt metrics
│   ├── audit_readonly_graphql/ # No ReadOnly action may reach a GraphQL mutation (make check-readonly-graphql)
│   ├── audit_sdk_context/  # Every client-go call in internal/ and cmd/ passes gl.WithContext(ctx); test files are its blind spot (make check-sdk-context)
│   ├── audit_tenancy/      # Holds the tenant policy register (internal/tenancy) to the code: sites, values, refusals, charges, reasons, and nothing shaped like a limit, in a shape its tripwire reads, outside a row or an exemption (docs/development/cmd-utilities.md lists what it cannot see); -compare-binaries proves a move changed no code (make check-tenancy)
│   ├── audit_graphql_documents/ # Every raw GraphQL document under ./internal/... is one the pinned GitLab schema accepts, and every document the server sends, client-go's included, is one the release pin accepts (make check-graphql-documents)
│   ├── gen_graphql_schema/ # Pins the GitLab GraphQL schema from a live introspection (make gen-graphql-schema) and the REST record's release's from GitLab's CI dump (make gen-graphql-release-schema); --check gates both
│   ├── gen_action_grants/  # Derives each action's requests from its handlers and joins them to what GitLab declares a fine-grained token needs: action-requests.json, the compiled table and the site's reference/fine-grained-permissions.mdx with its Spanish twin (make gen-action-grants; check-action-grants and check-action-grants-derivation gate it)
│   ├── audit_test_goroutines/ # Off-goroutine testing.T abort audit (--check gate)
│   ├── audit_test_names/   # Test naming convention (+ -apply/-dry-run; -check-files gates test-file naming)
│   ├── audit_test_subtests/ # Case loops that assert without a t.Run subtest (-fix rewrites the unambiguous ones)
│   ├── audit_test_closed_servers/ # httptest servers closed while their address is still used later in the function (make check-closed-servers)
│   ├── bench_resources/    # What the server costs to run, and the charts the docs publish
│   ├── godoc_tool/         # Godoc auditor + fixer (audit/fix; was audit_godocs + add_docs; make check-godocs)
│   ├── format_md_tables/   # Markdown pipe-table normalizer
│   ├── coverage_recipes/   # gobco and gremlins over one package, and the gate over action specs (make coverage-conditions, coverage-mutants, check-spec-conditions)
│   ├── measure_conditions/ # Plan, measuring loop and job summary of the on-demand condition and branch coverage workflow (conditions.yml, dispatched by hand), and the whole-tree figures (make coverage-conditions-tree)
│   ├── sonar_scan/         # The SonarCloud analysis run locally and its quality gate (make sonar, sonar-status)
│   ├── fuzz_targets/       # The fuzz targets the weekly fuzzing workflow (fuzz.yml) runs with go test -fuzz
│   ├── merge_coverage/     # The e2e support packages' offline profile merged with the complete runs', their committed record and gate (make e2e-support-coverage, check-e2e-support-coverage)
│   ├── gen_action_catalog_manifest/ # ActionSpec group-builder manifest
│   ├── gen_brand/          # Every vector brand asset from one parametric geometry
│   ├── gen_icon_webp/      # Light/dark WebP icon fallbacks from icons.go
│   ├── gen_lhm_manifest/   # Capability arrays in lhm.plugin.json (LobeHub)
│   ├── gen_llms/           # llms.txt / llms-full.txt
│   ├── gen_testing_docs/   # docs/development/testing/testing.md test-metrics block
│   ├── gen_tool_reference/ # The site's per-domain tool reference, one page per catalog group in English and Spanish, from the catalog and domains.json (make gen-tool-reference; check-tool-reference gates it)
│   ├── gen_third_party_notices/ # THIRD_PARTY_NOTICES from the release binaries' build information, the packages they link and the module cache (GoReleaser's sboms, the Dockerfile, make mcpb)
│   ├── gen_model_corpus/   # Model evaluation corpus breadth ledger
│   ├── gen_model_results/  # Folds a model evaluation run's shards into the published record
│   └── internal/           # Helpers shared by the commands (actionrequests, apidocs, auditshared, committext, docgen, docwalk, mcpsurface, sdkroutes)
├── internal/
│   ├── config/             # Configuration loading (dotenv files, flags, env vars, HTTP env overlay)
│   ├── edition/            # Licensing tier model (Free/Premium/Ultimate)
│   ├── finegrained/        # What a fine-grained token needs per action: the table types, the phase A and B authority, the withheld words (issue 952, ADR-0024)
│   ├── gitlab/             # GitLab API client wrapper
│   ├── oauth/              # OAuth HTTP mode: token cache, GitLab verifier, RFC 9728 metadata
│   ├── serverpool/         # HTTP mode: per-token+URL server pool & LRU cache
│   ├── subscriptions/      # resources/subscribe: polled watchers, leases (ADR-0015)
│   ├── tenancy/            # Tenant policy register (ADR-0023): keys and mint costs, one row per decision, values, Validate; decides, never enforces
│   ├── telemetry/, mcpotel/ # OpenTelemetry export and MCP instrumentation
│   ├── gatewaycompat/, cachehints/, capguard/ # Gateway compatibility, cache hints, capability guard
│   ├── toolutil/           # Shared tool utilities (errors, pagination, markdown, logging)
│   ├── graphqlschema/      # Pinned GitLab GraphQL schemas, gitlab.com's and the release's (SDL embedded as text + provenance) and Validate()
│   ├── testutil/           # Shared test helpers (NewTestClient, RespondJSON); NewTestClient validates every GraphQL document against the pinned schema; netfixture/ is the dead endpoint and the stoppable server a test uses instead of a closed httptest server; docblocks/ reads a block a site page prints by its e2e=<case> fence key
│   ├── tools/              # Tool orchestration layer + 182 sub-packages
│   │   ├── action_catalog.go # Canonical action catalog built from domain ActionSpecs
│   │   ├── actiongrants/   # The generated fine-grained table (table_gen.go, never edited) the catalog reads each action's requirement from
│   │   ├── register.go     # RegisterAll() — projects individual tools from the canonical action catalog
│   │   ├── register_meta.go # RegisterMetaStandaloneTools(): the standalone utilities (gitlab_discover_project, the gitlab_interactive_* flows) on the meta and individual surfaces; the catalog groups are registered by RegisterMetaCatalog (meta_catalog.go)
│   │   ├── dynamic/        # Low-token dynamic find/execute surface
│   │   ├── dynamiccatalog/ # Build(): the dynamic catalog assembled the way the server assembles it
│   │   ├── toolvisibility/ # Apply(): the post-registration pass over the tools outside the catalog, shared by cmd/server and the evaluator
│   │   ├── branches/       # Branch & protected branch tools
│   │   ├── commits/        # Commit tools
│   │   ├── issues/         # Issue CRUD tools
│   │   ├── mergerequests/  # Merge request CRUD tools
│   │   ├── projects/       # Project CRUD tools
│   │   └── ...             # 182 sub-packages (183 packages with the root)
│   ├── resources/          # MCP resource implementations
│   ├── prompts/            # MCP prompt implementations
│   ├── completions/        # Argument completion handler
│   ├── progress/           # MCP progress notifications
│   └── elicitation/        # MCP elicitation capability
├── docs/                   # Contributor documentation only: development/ and a README pointing users at the site (ADR-0025)
│   └── development/        # adr/ (Architectural Decision Records), testing/ (generated), static analysis, cmd utilities, tool surfaces, and the internal architecture, error handling, GraphQL integration, capability APIs and distribution pages (architecture.md, error-handling.md, graphql.md, capabilities.md, distribution.md)
├── site/                   # The user documentation: an Astro Starlight site, published at https://docs.jmrp.io/gitlab-mcp-server/
│   ├── src/content/docs/   # One .mdx page per slug, its Spanish twin under es/; reference/tools/ (make gen-tool-reference) and reference/fine-grained-permissions.mdx (make gen-action-grants) are generated
│   ├── src/data/           # Generated figures the pages read: stats.json (audit_metrics), token-footprint.json (audit_tokens), resource-benchmark.json (bench_resources); home.ts, the landing data, is hand-written
│   └── scripts/            # The site's own checks (i18n:check, facts:check, chips:check, llms:check and version:check among them) and its llms.txt generator
├── plan/                   # Untracked working area: ignored by git, never committed
├── .github/                # Copilot agents, skills, instructions
├── .gitignore
├── go.mod
├── go.sum
├── Makefile
└── README.md
```

## Development Conventions

### Go Standards

- Follow idiomatic Go and the repository's consolidated `golangci-lint` configuration (`goimports`, `gofumpt`, `gci`, `govet`, `staticcheck`, `gosec`, and related checks)
- Prefer standard library over third-party when equivalent
- All exported types and functions must have doc comments
- Error wrapping with `fmt.Errorf("context: %w", err)`
- Use `context.Context` consistently for cancellation/timeouts
- Table-driven tests with `t.Run()` subtests

### MCP Patterns

- Each GitLab operation is defined once as a typed `ActionSpec` and projected into meta, dynamic, `gitlab://tools`, and individual surfaces
- Use `jsonschema` struct tags for tool input documentation
- Register runtime surfaces from the canonical action catalog only; ordinary GitLab actions must not add package-local `RegisterTools` functions or package-level meta registration paths
- Resources for read-only data (project info, user info, etc.)
- Graceful shutdown via signal handling
- Dynamic mode (`GITLAB_MCP_TOOL_SURFACE=dynamic`) exposes `gitlab_find_action` and `gitlab_execute_action` over the canonical action catalog shared with meta-tools. It is the default tool surface; set `GITLAB_MCP_TOOL_SURFACE=meta` for consolidated domain meta-tools.
- When adding GitLab actions, add or update domain-local `ActionSpecs` and the generated/audited catalog manifest. Meta-tools, dynamic find/execute, `gitlab://tools` resources, LLM files, and individual tool projection consume that catalog. Do not add package-local `RegisterTools` functions for ordinary GitLab API actions.
- For the detailed developer architecture of individual tools, meta-tools, dynamic mode, and the canonical action core, see `docs/development/tool-surfaces-and-action-core.md`.

### GitLab Integration

- Stdio mode uses `GITLAB_URL`; HTTP mode requires `--gitlab-url` (one instance fixes it, several publish an allow-list the `GITLAB-URL` header selects from) unless `--allow-any-gitlab-url` is passed, which lets the header name any host and is meant for single-user local deployments only
- Authentication via `GITLAB_TOKEN` (Personal Access Token); the token is read from the environment or a dotenv file (`~/.gitlab-mcp-server.env`, or the file `GITLAB_MCP_ENV_FILE` names), never from a working-directory `.env` and never from a flag
- A fine-grained personal access token (scopes `["granular"]`) is unknown authority, never read-only: its grant, read with the token itself and judged per action against what GitLab declares (`internal/finegrained`, `internal/tools/actiongrants`), decides what each session is listed and may call, per request and never through a shared catalog, shape or manifest key (ADR-0024, [fine-grained tokens](https://docs.jmrp.io/gitlab-mcp-server/operations/fine-grained-tokens/)). Refusals name the action by its canonical ID rather than a tool name; `make check-action-grants-derivation`, `make check-action-grants` and `make audit-1to1-grants` (steps 26 to 28 of `make analyze`) hold the derivation and the table
- Self-signed TLS certificates: skip verification when `GITLAB_MCP_SKIP_TLS_VERIFY=true`
- All API calls must respect `context.Context` for cancellation
- Rate limiting awareness and retry logic

### Adding or Changing a Limit

- A decision about who a caller is and what it may hold, spend or be told (a ceiling, a rate, a budget, a lifetime, what zero means for a setting, a refusal and its code) is decided in the tenant policy register, `internal/tenancy` (ADR-0023), and enforced where the resource is counted; never write one as a literal in the layer that enforces it
- The procedure: write the row in the `decisions_*.go` file for its question and its values in `values.go` (codes in `codes.go`), with its key from `key.go` (a new key carries its mint cost and evidence); pin the value in the table `TestValues_HoldTheirPins` reads and add the ID to `specRequirementIDs`, both lists of current pins; run `go test ./internal/tenancy`, where `Validate` refuses a share on any key a caller can mint and a per-caller ceiling on a process resource with no process partner; make the layer read the constant and declare its sites on the row; answer the specification's validation checklist (`docs/development/tenant-policy-spec.md`) in the pull request
- The gate is `make check-tenancy` (step 23 of `make analyze`, and CI), and every rule applies to every row
- A change that moves policy without changing it is proved by `make tenancy-code-identity`: against its parent when it inserts no line and adds no importer of the register, otherwise against the parent with the change's own `internal/tenancy` import lines added as blank imports at the same positions (`BASE_TREE`). A rule promoted into the register is proved by an oracle test and a fuzz target against a verbatim copy of the code it replaced, not by the binary
- A disagreement the register records is a finding with its own issue (`tenancy.FindingIssue`), fixed there and never on the way

### Testing

- Unit tests for every tool handler
- Use `httptest` for mocking GitLab API responses in unit tests
- Test naming: `TestToolName_Scenario_ExpectedResult`
- CI fails below 90% total coverage (`COVERAGE_MIN` in `.github/workflows/ci.yml`); aim for 100% on the packages you touch
- **After completing a test-focused phase or milestone, run `go run ./cmd/gen_testing_docs/` or `make gen-testing-docs`** to refresh `docs/development/testing/testing.md`, then verify with `go run ./cmd/gen_testing_docs/ --check`

### Verification After Changes

After implementing changes, run targeted analysis on the **changed files/packages only**:

```bash
# Go files — run on affected packages (replace path with changed package)
go test ./internal/tools/{domain}/ -count=1
golangci-lint run --build-tags e2e ./internal/tools/{domain}/

# Markdown files: run on the specific changed .md and .mdx files
npx markdownlint-cli2 path/to/changed.md

# README.md, docs/ and site tables: normalize pipe tables, or verify with --check
go run ./cmd/format_md_tables/
go run ./cmd/format_md_tables/ --check

# Site pages: every English page needs its Spanish twin, and these checks hold the pair
(cd site && pnpm run i18n:check && pnpm run facts:check && pnpm run chips:check && pnpm run llms:check && pnpm run version:check)
(cd site && pnpm run analyze)   # the whole site gate: build, then lint, which reads what the build wrote
```

- 3 analysis gates available: `golangci-lint` (v2; includes Go linters and formatters such as `goimports`, `gofumpt`, `gci`, `govet`, `modernize`, `gosec`, and `staticcheck`), `govulncheck`, and `markdownlint-cli2`
- Configuration: `.golangci.yml` (Go linters/formatters), `.markdownlint-cli2.jsonc` (Markdown rules)
- Markdown table formatting: when creating or editing pipe tables in `README.md`, `docs/` or `site/src/content/docs/`, use `go run ./cmd/format_md_tables/` to normalize column padding and alignment markers, then verify with `go run ./cmd/format_md_tables/ --check`
- Documentation: user documentation lives only on the site (`site/src/content/docs/`), and an English page changes together with its Spanish twin under `es/`; `pnpm run i18n:check` fails on a page without its twin and on a Spanish code block that differs from its English one outside comments, and keeping the prose in step is the author's job. `docs/development` is for contributors (ADR-0025)
- Formatting: always run `make analyze-fix` before committing to apply configured Go formatters (`goimports`, `gofumpt`, `gci`) and Markdown fixes
- Full project: `make analyze` (all analysis gates), `make analyze-fix` (auto-fix), `make analyze-report` (LLM report)
- See `docs/development/static-analysis.md` for full documentation

### End-to-End Tests

E2E tests under `test/e2e/gitlab` drive the **real `cmd/server` binary over stdio** against a real GitLab instance (build tag `e2e`):

```bash
# Ephemeral GitLab CE, with the runner and the Bitbucket fixture
make test-e2e-ce

# The licensed run: the same shared package plus the Premium and Ultimate one
make test-e2e-ee

# Enterprise Edition without a license, which has what Community Edition has not
make test-e2e-ee-free

# A self-hosted instance from .env (GITLAB_URL, GITLAB_TOKEN)
make test-e2e-gitlab

# Compile-only check (no GitLab needed)
go test -tags e2e -c -o NUL ./test/e2e/gitlab/...       # Windows
go test -tags e2e -c -o /dev/null ./test/e2e/gitlab/...  # Linux
```

- Requires `GITLAB_URL` and `GITLAB_TOKEN` (the user needs create/delete project permissions); the Docker targets provision both
- The runtime a test needs is decided by its **package**, not by a build tag or a name: `common` runs anywhere, `ce` holds what only holds without a license, `eebuild` what any Enterprise Edition build has and Community Edition has not, `ee` needs Premium or Ultimate. A package pointed at the wrong runtime refuses before writing anything
- Every scenario names its actions by canonical catalog ID as typed `harness.ActionID` constants and runs on the dynamic, meta and individual surfaces as subtests. `make check-e2e-static` fails on a catalog action no scenario names and on an ID written as a bare string
- The suite records what the server actually dispatched; `make audit-e2e-coverage` reports it and `make audit-e2e-gaps` prints the work list
- Docker mode also writes `E2E_FIXTURE_URL` and `E2E_GITLAB_INTERNAL_URL` for deterministic webhook, custom emoji, and push mirror tests without public Internet dependencies. Tests that call public URLs are opt-in behind `E2E_EXTERNAL_NETWORK=true`, which `make test-e2e-ce` and `make test-e2e-ee` turn on unless the caller set it (in the environment or `.env`), and refuse to start without
- `make test-e2e-ce` and `make test-e2e-ee` are the complete runs: they pull a GitLab or runner image only when the registry has a newer one than the daemon holds, and stop before the stack starts when Docker cannot confirm that the local image is the one its tag names today (a registry it cannot ask, an image with no recorded digest, a failed pull; issue 2144), pinning by digest being the way out on a host whose registry is unreachable; both start the Bitbucket fixture, and they fail on a skip `cmd/audit_e2e_coverage/skip_declarations.go` does not declare for their runtime (`audit_e2e_coverage -check-skips`), so a scenario that cannot run asserts what the runtime does instead of skipping. An offline host runs them with `E2E_GATE_SKIPS=false`, which is not a complete run
- Every Docker run, complete or not, stops before `go test` when the GitLab it booted is newer than the release the fine-grained action table records (`audit_e2e_coverage -check-release`, issue 1155), and the harness refuses `make test-e2e` against such an instance the same way: re-record the table (`make gen-api-live`, `make gen-action-grants`, commit) rather than pinning the gate's image. A run that is not complete goes ahead on an older release in phase A and says so; a complete run asks the gate with `-complete` and stops on any release but the table's own, an older one and the prerelease right after the table's included (issue 2144), naming the image that pins the table's release

### Model Evaluation (Docker)

`test/e2e/modeleval` puts the corpus to a model against the **real binary** and a real GitLab. It asks a paid provider, so nothing schedules it:

```bash
# Rehearse the whole pipe with no provider call and no cost
MODELEVAL_MODELS=fake:perfect make modeleval-ce

# A real run needs a key, consent and a ceiling
MODELEVAL_SPEND=yes MODELEVAL_BUDGET_USD=25 \
MODELEVAL_MODELS='anthropic:claude-haiku-4-5-20251001' make modeleval-ce

# The same against a licensed GitLab EE, which the licensed cases need
MODELEVAL_SPEND=yes MODELEVAL_MODELS='...' make modeleval-ee
```

- `MODELEVAL_SURFACES` defaults to `dynamic,meta`; `MODELEVAL_CASES` narrows the run to named case IDs.
- A run writes observation and scores nothing. Fold it in with `make model-results-record MODELEVAL_SHARDS=dist/modeleval/ce`, and keep the shards: they are the only thing a corrected scoring rule can be re-applied to.
- A prompt may not name its own case's answer. `TestContract_NoStimulusNamesItsOwnAnswer` gates that on every `go test ./internal/...`.

### Build & Cross-Compilation

```bash
# Build for current platform
go build -o dist/gitlab-mcp-server ./cmd/server

# Cross-compile all targets
GOOS=linux GOARCH=amd64 go build -o dist/gitlab-mcp-server-linux-amd64 ./cmd/server
GOOS=linux GOARCH=arm64 go build -o dist/gitlab-mcp-server-linux-arm64 ./cmd/server
GOOS=windows GOARCH=amd64 go build -o dist/gitlab-mcp-server-windows-amd64.exe ./cmd/server
GOOS=windows GOARCH=arm64 go build -o dist/gitlab-mcp-server-windows-arm64.exe ./cmd/server
GOOS=darwin GOARCH=amd64 go build -o dist/gitlab-mcp-server-darwin-amd64 ./cmd/server
GOOS=darwin GOARCH=arm64 go build -o dist/gitlab-mcp-server-darwin-arm64 ./cmd/server
```

### Release Process

When creating a new release and uploading binaries to GitHub Releases:

1. Build cross-platform binaries with `make release` (uses GoReleaser locally, flattens `dist/` to match GitHub Release asset names)
2. **Release link names MUST be exact filenames** (e.g. `checksums.txt.sigstore.json`, `gitlab-mcp-server-linux-amd64`). Never add descriptive suffixes like `(GPG signature)` — the Homebrew formula, winget, the installers and `scripts/fetch-release-assets.sh` look assets up by exact name and will not find a decorated one
3. The full chain (draft-then-publish, `.mcpb` bundle, npm, PyPI and NuGet trusted publishers, Homebrew tap, winget, `server.json` stamping, and how to rehearse it with `gh workflow run release.yml --ref <branch>`) is documented in `docs/development/release-process.md`

### Git Workflow

- Use conventional commits: `feat:`, `fix:`, `docs:`, `test:`, `refactor:`, `chore:`
- Develop on feature branches: `feature/tool-name`, `fix/description`
- Main branch protected, merge via pull requests

## Key Environment Variables

| Variable                 | Description                       | Example            |
| ------------------------ | --------------------------------- | ------------------ |
| `GITLAB_URL`             | GitLab instance URL. In HTTP mode it is `--gitlab-url`, required unless `--allow-any-gitlab-url` is passed; one value fixes the instance, several publish an allow-list the `GITLAB-URL` header must select from | `https://gitlab.example.com` |
| `GITLAB_TOKEN`           | Personal Access Token (stdio mode) | `glpat-...`        |
| `GITLAB_MCP_SKIP_TLS_VERIFY` | Skip TLS certificate verification | `true`             |
| `GITLAB_MCP_TOOL_SURFACE`           | Explicit tool catalog selector: `dynamic`, `meta`, or `individual` | `dynamic` (default when unset) |
| `GITLAB_MCP_CAPABILITY_SURFACE`     | Resource and prompt catalog selector: `full` or `minimal`; pair `minimal` with dynamic experiments when startup context must be tiny | `full` (default)   |
| `GITLAB_MCP_META_PARAM_SCHEMA`      | Meta-tool input-schema strategy: `opaque` (default), `compact` (~9.3x), or `full` (~26.5x). Independent of `GITLAB_MCP_TOOL_SURFACE`. Per-action call shapes and input schemas are discoverable through `gitlab://tools` and `gitlab://tools/{id}` for every surface | `opaque` (default) |
| `GITLAB_MCP_READ_ONLY`       | Read-only mode: removes mutating operations per action; reads keep working on every surface | `false` (default)  |
| `GITLAB_MCP_SAFE_MODE`       | Safe mode: intercepts mutating operations per action and returns a preview card naming the action and echoing its arguments (`toolutil.FormatSafeModePreviewMarkdown`) | `false` (default)  |
| `GITLAB_MCP_TIER`            | Licensing tier selector: `free`/`ce`, `premium`, or `ultimate`. When set, used verbatim; when unset, detected from the plan GitLab 19.6 and later report in `GET /version`, then from `GET /license`, then from the plans of the namespaces the token administers (`GET /namespaces`), then, on GitLab.com and on an enterprise build from 18.11, from the plans of the groups the token is a member of (a paged GraphQL read, one query per page of 100), falling back to `free`. Tier gates Enterprise/Premium tools AND per-field schema pruning (see `pruneSchemaFieldsByTier` in `internal/tools/action_catalog.go`) | `free` (default)   |
| `GITLAB_MCP_LANGUAGE`        | Language of the texts a client shows a person directly (elicitation questions, form field titles, progress messages): `en` or `es`, per process, both transports (also `--language`); what the model reads and the four listings stay English. The message catalog is `internal/i18n`, see `docs/development/i18n.md` | `en` (default) |
| `MODELEVAL_MODELS`       | `test/e2e/modeleval`: comma-separated `provider:model;key=value` specs to ask; `fake:perfect` replays the corpus key with no provider call | —                  |
| `MODELEVAL_SPEND`        | `test/e2e/modeleval`: consent to call a real provider (`yes`, `true`, `1`) | `no` (default)     |
| `MODELEVAL_BUDGET_USD`   | `test/e2e/modeleval`: ceiling in US dollars a run stops at | —                  |
| `MODELEVAL_SURFACES`     | `test/e2e/modeleval`: surfaces to measure; individual is left out by cost | `dynamic,meta`     |
| `MODELEVAL_CASES`        | `test/e2e/modeleval`: comma-separated case IDs; empty asks every case | _(all)_            |
| `GITLAB_MCP_MAX_HTTP_CLIENTS`       | Maximum unique (token, GitLab URL) server entries kept in the HTTP pool; bounds pooled entries, not sessions (also `--max-http-clients` flag) | `100` (default)    |
| `GITLAB_MCP_SESSION_TIMEOUT` | Idle MCP session timeout, HTTP mode with `--stateless=false` only (also `--session-timeout` flag) | `30m` (default)  |
| `GITLAB_MCP_ACTION_TIMEOUT`         | Cancel an action still running after this long, both transports (also `--action-timeout` in HTTP mode; `0` disables, max 24h). Above the longest wait any action offers | `65m`            |
| `GITLAB_MCP_DRAIN_DELAY`            | HTTP mode: after `SIGTERM`, answer `/health` with `503 draining` for this long before closing the listener, so a polling balancer removes the instance first (also `--drain-delay`; max 5m) | `0`              |
| `GITLAB_MCP_RATE_LIMIT_RPS`         | Per-credential rate limit, in req/s, on every call that reaches GitLab (`tools/call`, `resources/read`, `resources/subscribe`, `subscriptions/listen`, `prompts/get`), plus `tools/list` on a bucket of its own refilled a tenth as fast, charged for spending the processor every tenant shares rather than for reaching GitLab, and first on one bucket the whole process shares, 3000 tools a second and not configurable; `0` disables both. Both transports: `0` in stdio, `10` in HTTP mode, where `--rate-limit-rps` overrides it; on stdio the variable is the only switch, since stdio ignores the flag and says so at startup (issue 1045), and its default of `0` there is issue 959's position on MCP's "Rate limit tool invocations" | `0` / `10` (HTTP) |
| `GITLAB_MCP_RATE_LIMIT_BURST`       | Token-bucket burst size when RPS > 0 (also `--rate-limit-burst` flag) | `40` (default)   |
| `GITLAB_MCP_DISCOVERY_RATE_LIMIT_RPS`, `GITLAB_MCP_DISCOVERY_RATE_LIMIT_BURST` | HTTP mode: one token bucket per client address, an IPv6 one by its `/64`, for the two server cards and the RFC 9728 metadata, refused `429` with `Retry-After: 1` (register row `RTC-008`; also `--discovery-rate-limit-rps` and `--discovery-rate-limit-burst`; `0` for either turns it off) | `20` / `200`     |
| `GITLAB_MCP_AUTH_MODE`              | HTTP mode auth: `legacy` (default) or `oauth` (RFC 9728 Bearer verification) | `legacy` (default) |
| `GITLAB_MCP_OAUTH_CACHE_TTL`        | OAuth token identity cache TTL (also `--oauth-cache-ttl` flag) | `15m` (default)  |

This table is the subset an assistant meets most often. Every variable, its bounds and its flag are listed in `docs/development/configuration.md`; the [environment variable](https://docs.jmrp.io/gitlab-mcp-server/reference/environment/) and [CLI](https://docs.jmrp.io/gitlab-mcp-server/reference/cli/) pages are the user-facing references. In HTTP mode an explicitly passed flag wins over the environment variable, which wins over the default (`internal/config/http_overlay.go`).

**HTTP-only flags** (no environment variable equivalent; two of many, the rest are in `docs/development/configuration.md`):

| Flag                       | Description                                                    | Default            |
| -------------------------- | -------------------------------------------------------------- | ------------------ |
| `--trusted-proxies`        | Addresses or CIDR ranges of the proxies whose `--trusted-proxy-header` is believed (e.g. `127.0.0.1,10.0.0.0/8`), and `unix` for the proxy on a socket `--http-addr`, where a list without it refuses startup; required with it | _(empty)_          |
| `--trusted-proxy-header`   | HTTP header with real client IP for rate limiting behind proxies (e.g. `CF-Connecting-IP`, `X-Forwarded-For`); believed only from `--trusted-proxies` | _(empty)_          |

**General flags** (both stdio and HTTP modes):

| Flag           | Default | Description                                                    |
| -------------- | ------- | -------------------------------------------------------------- |
| `--shutdown`   | `false` | Terminate all running instances of this binary and exit. Used by external updaters (pe-agnostic-store) before replacing the binary on disk. |
| `--probe`      | `false` | Ask the running instance's `/health` and exit 0 when it answers; the image's `HEALTHCHECK`. Reads the listener off the instance's own flags, or probes the URL, `unix:<path>` or `host:port` given after the flag. |

## AI Assistance Infrastructure

This project includes 7 agents, 18 skills, and 8 instruction files in `.github/` for AI-assisted development. See `CLAUDE.md` at the project root for a comprehensive catalog of all agents, skills, workflows, and when to use each one.

Key agents: `go-mcp-expert` (primary coding), `test-expert` (testing, coverage, false-pass detection), `plan-expert` (strategic planning), `debug` (debugging), `se-reviewer` (OWASP + architecture), `documentation-writer` (project docs with Context7 + web research).

## Language Policy

> **All project artifacts must be written in English.** The Spanish half of the user documentation site and the server's Spanish message catalog are the two exceptions.

| Artifact                                     | Language |
| -------------------------------------------- | -------- |
| Source code (every `.go` file, except the templates of `internal/i18n/catalog_es.go`) | English  |
| Comments and doc comments                    | English  |
| Commit messages                              | English  |
| Documentation (`README`, `docs/development`, the site's English pages, `plan/`) | English  |
| The site's Spanish twin pages (`site/src/content/docs/es/`) and the Spanish text beside their English sources (an `es` field, a `labelEs`, `site/src/content/i18n/es.json`) | Spanish |
| The templates of the Spanish message catalog (`internal/i18n/catalog_es.go`) and the Spanish its tests compare a render against | Spanish |
| MCP tool names, descriptions, error messages | English  |
| Test names and assertions                    | English  |
| ADRs, specs, instructions                    | English  |
| Git branch names                             | English  |

Conversations with the developer may be in any language, but **every file committed to this repository must be in English**, with the two exceptions the table names: the Spanish half of the user documentation, which translates the English page it sits beside and changes with it, and the Spanish message catalog, which translates the English catalog (`internal/i18n/catalog_en.go`) key by key and is what `GITLAB_MCP_LANGUAGE=es` shows a person (issue 1547). Its comments and the names around it stay English like any other Go file.

- **Tests with HTTP mocks or goroutines**: never `t.Fatal` inside handler
  literals or `go` statements — follow
  `.github/instructions/test-goroutines.instructions.md`.
