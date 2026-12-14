// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/docgen"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/mcpsurface"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cmdutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	// maxFullDescRunes caps the length of tool descriptions in llms-full.txt to
	// keep the file scannable. When a description exceeds this limit, generation
	// falls back to its first sentence; if that is still too long, the text is
	// hard-truncated at the rune boundary.
	maxFullDescRunes = 600
	toolName         = "gen_llms"
	llmsFileName     = "llms.txt"
	llmsFullFileName = "llms-full.txt"

	// fmtH3 is the heading this generator writes a tool or a prompt under. It
	// is spelled here rather than taken from internal/toolutil, because these
	// documents are written for a reader to grep and not returned from a tool,
	// so nothing about them is the card's business.
	fmtH3 = "### %s\n\n"

	// llms-full.txt is ~2.9 MB / ~750K tokens: a good grep and RAG corpus, but
	// larger than any production context window and beyond the fetch ceiling some
	// AI crawlers apply. These companions make the same content usable.
	//
	// llmsMediumFileName is the one a model can actually load: every tool and
	// action with its description and action list, but without the per-action
	// JSON schemas that account for most of the bulk.
	llmsMediumFileName = "llms-medium.txt"

	// The per-section splits let a consumer fetch only the surface it cares
	// about instead of the whole catalog.
	llmsFullMetaFileName       = "llms-full-meta-tools.txt"
	llmsFullIndividualFileName = "llms-full-individual-tools.txt"
	llmsFullCapabilityFileName = "llms-full-resources-prompts.txt"

	// repoBlobBaseURL prefixes every repository-relative target in llms.txt.
	// Only what the documentation site does not carry is linked that way:
	// PRIVACY.md and the contributor documents under docs/development.
	// The file is published at the docs domain
	// (https://docs.jmrp.io/gitlab-mcp-server/llms.txt), where a relative path
	// such as "PRIVACY.md" resolves against that host and 404s because the
	// repository is not part of the built site. Absolute blob URLs resolve from
	// anywhere: the docs domain, the repository, or an AI crawler that fetched
	// llms.txt with no base context.
	repoBlobBaseURL = "https://github.com/jmrplens/gitlab-mcp-server/blob/main/"

	// siteBaseURL prefixes every user documentation page and every AI-facing
	// artifact published as part of the site. The site is the one home of the
	// user documentation, so a page is linked there by its slug with a
	// trailing slash, the address the site serves it at, and never as a copy
	// in the repository.
	siteBaseURL = "https://docs.jmrp.io/gitlab-mcp-server/"

	// clientsPage is the site page holding each MCP client's configuration,
	// named twice in llms.txt: once where the install instructions send an
	// assistant for the client it is configuring, and once in the list of
	// setup pages.
	clientsPage = "install/clients/"

	llmsSummaryItemFormat = "- %s: %s\n"
	llmsBoldTitleFormat   = "**%s**\n\n"
)

// llmsCatalog holds the full introspection result of one MCP server build,
// across every surface relevant to llms.txt and llms-full.txt generation.
//
// Individual lists GitLab.com Enterprise individual tools. IndividualSelfManaged
// is the same population for self-managed GitLab. MetaBase/MetaEnterprise/
// MetaGitLabComEnterprise cover the three meta-tool surfaces. Dynamic
// contains the two-tool find/execute dynamic surface. MetaRoutes maps
// each meta-tool name to its action catalog (used for per-action output
// schemas in llms-full.txt). Resources and ResourceTemplates hold the
// static resources plus templates; Prompts lists the registered MCP prompts.
//
// GitLab.com's Enterprise surface is not a superset of a self-managed one:
// the actions GitLab serves only on a self-managed or Dedicated instance
// (the Orbit administrator writes, issue 2083) are absent from it.
// IndividualSelfManagedOnly holds the self-managed individual tools GitLab.com
// does not register, and MetaSelfManagedOnlyRoutes, per meta-tool, the
// self-managed routes GitLab.com's catalog does not hold, so every served
// action is described somewhere in the references.
type llmsCatalog struct {
	Individual                []*mcp.Tool
	IndividualSelfManaged     []*mcp.Tool
	IndividualSelfManagedOnly []*mcp.Tool
	MetaBase                  []*mcp.Tool
	MetaEnterprise            []*mcp.Tool
	MetaGitLabComEnterprise   []*mcp.Tool
	Dynamic                   []*mcp.Tool
	MetaRoutes                map[string]toolutil.ActionMap
	MetaSelfManagedOnlyRoutes map[string]toolutil.ActionMap
	Resources                 []*mcp.Resource
	ResourceTemplates         []*mcp.ResourceTemplate
	Prompts                   []*mcp.Prompt
}

// Seams over os.Exit and run, so the exit code this command hands the process
// is reachable from a test rather than only from a process, and so both of its
// branches can be driven without building the real catalog or rewriting the
// committed llms files.
var (
	osExit  = os.Exit
	runLLMS = run
)

// main regenerates the llms files, or with --check reports that they have
// drifted.
func main() {
	osExit(runMain(os.Args[1:], os.Stderr))
}

// runMain parses args, the command line with the program name already removed,
// and returns the process exit code.
//
// The flag set is ContinueOnError rather than the package-level ExitOnError
// one, so a bad flag is an exit code this function returns instead of an
// os.Exit the seam above never sees; -h is the one parse failure that exits
// clean, as ExitOnError would.
func runMain(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet(toolName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	checkOnly := fs.Bool("check", false, "validate generated llms files without writing them")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runLLMS(defaultLLMSSurface(), *checkOnly); err != nil {
		fmt.Fprintf(stderr, "failed to generate llms files: %v\n", err)
		return 1
	}
	return 0
}

// llmsSurface names the introspection calls run makes against the MCP
// surface. main passes the real ones through defaultLLMSSurface; a test can
// substitute a small canned surface, so the generator's own rendering is
// observable without building the full catalog for every case.
//
// None of them returns an error: every one reads the catalog compiled into this
// binary over an in-process transport. What run can still fail at is the
// filesystem either side of them.
type llmsSurface struct {
	newStubClient       func() (*gitlabclient.Client, func())
	newGitLabComClient  func() *gitlabclient.Client
	resources           func(*gitlabclient.Client) ([]*mcp.Resource, []*mcp.ResourceTemplate)
	listTools           func(client *gitlabclient.Client, meta bool) []*mcp.Tool
	listToolsEnterprise func(*gitlabclient.Client) []*mcp.Tool
	dynamicTools        func(*gitlabclient.Client) []*mcp.Tool
	actionCatalog       func(*gitlabclient.Client) *actioncatalog.Catalog
	prompts             func(*gitlabclient.Client) []*mcp.Prompt
}

// defaultLLMSSurface is the surface the command introspects: the in-process
// stub and GitLab.com clients, and the real registration paths behind them.
func defaultLLMSSurface() llmsSurface {
	return llmsSurface{
		newStubClient:       mcpsurface.NewStubClient,
		newGitLabComClient:  mcpsurface.NewGitLabComClient,
		resources:           mcpsurface.Resources,
		listTools:           listTools,
		listToolsEnterprise: listToolsEnterprise,
		dynamicTools:        mcpsurface.DynamicTools,
		actionCatalog:       buildMetaActionCatalog,
		prompts:             mcpsurface.Prompts,
	}
}

// buildMetaActionCatalog builds the Enterprise meta action catalog whose
// per-action output schemas llms-full.txt embeds.
func buildMetaActionCatalog(client *gitlabclient.Client) *actioncatalog.Catalog {
	return cmdutil.Must(tools.BuildActionCatalog(client, tools.ActionCatalogOptions{Enterprise: true}))
}

// run introspects the live MCP catalog and regenerates llms.txt and
// llms-full.txt in the project root.
func run(surface llmsSurface, checkOnly bool) error {
	rootDir, err := mcpsurface.ProjectRoot()
	if err != nil {
		return err
	}

	client, closeStub := surface.newStubClient()
	defer closeStub()
	gitLabComClient := surface.newGitLabComClient()
	version := readVersion(rootDir)
	res, resTpl := surface.resources(client)
	individualSelfManaged := surface.listTools(client, false)
	individualGitLabCom := surface.listTools(gitLabComClient, false)
	metaBase := surface.listTools(client, true)
	metaEnterprise := surface.listToolsEnterprise(client)
	metaGitLabComEnterprise := surface.listToolsEnterprise(gitLabComClient)
	dynamicTools := surface.dynamicTools(gitLabComClient)
	metaCatalog := surface.actionCatalog(gitLabComClient)
	metaRoutes := metaCatalog.ActionMaps()
	selfManagedRoutes := surface.actionCatalog(client).ActionMaps()
	promptList := surface.prompts(client)
	catalog := llmsCatalog{
		Individual:                individualGitLabCom,
		IndividualSelfManaged:     individualSelfManaged,
		IndividualSelfManagedOnly: toolsMissingFrom(individualSelfManaged, individualGitLabCom),
		MetaBase:                  metaBase,
		MetaEnterprise:            metaEnterprise,
		MetaGitLabComEnterprise:   metaGitLabComEnterprise,
		Dynamic:                   dynamicTools,
		MetaRoutes:                metaRoutes,
		MetaSelfManagedOnlyRoutes: routesMissingFrom(selfManagedRoutes, metaRoutes),
		Resources:                 res,
		ResourceTemplates:         resTpl,
		Prompts:                   promptList,
	}

	// The reference files are rendered before llms.txt is, because llms.txt
	// quotes their sizes. That is the one fact a consumer needs before deciding
	// which of them to fetch, and it cannot be hand-written: llms-full.txt has
	// grown past every context window, and an index that does not say so sends
	// models at it anyway.
	references, buildErr := buildLLMSReferenceFiles(version, catalog)
	if buildErr != nil {
		return buildErr
	}

	if writeErr := writeLLMSTxt(version, catalog, referenceSizes(references), checkOnly); writeErr != nil {
		return writeErr
	}
	for _, file := range references {
		if writeErr := writeGeneratedFile(file.name, file.content, checkOnly); writeErr != nil {
			return fmt.Errorf("write %s: %w", file.name, writeErr)
		}
	}

	if checkOnly {
		fmt.Printf("Validated llms.txt and llms-full.txt\n")
		return nil
	}
	fmt.Printf("Generated llms.txt (%d max tools, %d base meta, %d GitLab.com enterprise meta, %d dynamic tools, %d resources, %d prompts)\n",
		len(catalog.Individual), len(catalog.MetaBase), len(catalog.MetaGitLabComEnterprise), len(catalog.Dynamic), len(catalog.Resources)+len(catalog.ResourceTemplates), len(catalog.Prompts))
	fmt.Printf("Generated llms-full.txt\n")
	return nil
}

// readVersion reads the VERSION file from the project root.
func readVersion(rootDir string) string {
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return "unknown"
	}
	defer func() { _ = root.Close() }()

	data, err := root.ReadFile("VERSION")
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(data))
}

// listTools returns either the enterprise individual catalog or the base
// meta-tool catalog, depending on meta. Both come from [mcpsurface], which
// registers what cmd/server registers for the surface, so the documented meta
// surface carries gitlab_server, as the served one does.
func listTools(client *gitlabclient.Client, meta bool) []*mcp.Tool {
	if meta {
		return mcpsurface.MetaTools(client, edition.Free)
	}
	return mcpsurface.IndividualTools(client, edition.Ultimate)
}

// listToolsEnterprise returns the Enterprise/Premium meta-tool catalog.
func listToolsEnterprise(client *gitlabclient.Client) []*mcp.Tool {
	return mcpsurface.MetaTools(client, edition.Ultimate)
}

// writeLLMSTxt generates the concise llms.txt overview. referenceSizeBytes maps
// each companion file to its rendered size, which the Optional section quotes.
func writeLLMSTxt(version string, catalog llmsCatalog, referenceSizeBytes map[string]int, checkOnly bool) error {
	var b strings.Builder
	resourceCount := len(catalog.Resources) + len(catalog.ResourceTemplates)
	domains := classifyMetaDomains(catalog.MetaBase)

	b.WriteString("# gitlab-mcp-server\n\n")
	b.WriteString("> A Model Context Protocol (MCP) server that exposes GitLab REST API v4 and GraphQL operations as tools for AI assistants.\n\n")
	fmt.Fprintf(&b, "gitlab-mcp-server v%s is a single self-contained binary (Go, no runtime to install) that runs locally via stdio or remotely via HTTP transport.\n", version)
	fmt.Fprintf(&b, "It provides up to %d individual MCP tools across %d GitLab API domains, %d base meta-tools, %d self-managed enterprise meta-tools, %d GitLab.com Enterprise meta-tools,\n",
		len(catalog.Individual), countDomains(catalog.Individual), len(catalog.MetaBase), len(catalog.MetaEnterprise), len(catalog.MetaGitLabComEnterprise))
	fmt.Fprintf(&b, "a default %d-tool dynamic find/execute surface, %d resources, %d prompts, and 4 MCP capabilities (completions, progress, elicitation, resource subscriptions). Cross-platform: Windows, Linux, macOS (amd64 + arm64).\n\n",
		len(catalog.Dynamic), resourceCount, len(catalog.Prompts))

	b.WriteString("Quick start:\n\n")
	b.WriteString("1. Install it, or skip installing entirely. Every channel ships the same binary: `npx -y @jmrp.io/gitlab-mcp-server` (npm), `uvx jmrplens-gitlab-mcp-server` (PyPI; `pipx install` and `pip install` take the same name), `dnx gitlab-mcp-server` (NuGet, .NET 10 SDK; `dotnet tool install -g` takes the same name), `brew install jmrplens/tap/gitlab-mcp-server` (Homebrew), `winget install --id jmrplens.gitlab-mcp-server -e` (Windows), the `ghcr.io/jmrplens/gitlab-mcp-server` Docker image, the one-click `gitlab-mcp-server.mcpb` Claude Desktop extension, `/plugin install jmrplens/gitlab-mcp-server` as an Agent Plugin, or a binary from the Releases page. The hosted endpoint at https://mcp.jmrp.io/gitlab installs nothing at all\n")
	b.WriteString("2. Create a GitLab personal access token with `api` scope. A `read_api` token is also admitted and is served the actions GitLab accepts from `read_api`, a few of which write; pair it with `GITLAB_MCP_READ_ONLY=true` for a session that writes nothing\n")
	b.WriteString("3. Add the server to your AI client's MCP configuration with that token in `GITLAB_TOKEN`\n\n")

	b.WriteString("Installing for an AI assistant:\n\n")
	fmt.Fprintf(&b, "If you are an AI assistant setting this up for a user from just this repository URL, write the MCP client configuration directly; there is no interactive setup to run. The default and recommended surface is dynamic mode over stdio (only two visible tools, lowest token cost). Minimum required: a GitLab personal access token in `GITLAB_TOKEN`; set `GITLAB_URL` only for self-managed instances (default `%s`).\n\n", config.DefaultGitLabURL)
	b.WriteString("The config schema differs by client. Most use a `mcpServers` key: Claude Desktop, Claude Code, Cursor, Windsurf, JetBrains, Kiro, Cline, Gemini CLI, LM Studio, and the GitLab Duo Agent Platform. VS Code and GitHub Copilot use a `servers` key, with `\"type\": \"stdio\"` on each entry. OpenCode uses `mcp` in `opencode.json`, where each entry carries `\"type\": \"local\"`, takes `command` as an array holding the program and its arguments, and names its variables `environment` rather than `env`. Zed uses `context_servers`, and OpenAI Codex uses TOML `[mcp_servers.gitlab]` in `~/.codex/config.toml`. The `mcpServers` form with Docker:\n\n")
	b.WriteString("```json\n")
	b.WriteString("{\n")
	b.WriteString("  \"mcpServers\": {\n")
	b.WriteString("    \"gitlab\": {\n")
	b.WriteString("      \"command\": \"docker\",\n")
	b.WriteString("      \"args\": [\"run\", \"-i\", \"--rm\", \"-e\", \"GITLAB_TOKEN\", \"ghcr.io/jmrplens/gitlab-mcp-server:latest\"],\n")
	b.WriteString("      \"env\": { \"GITLAB_TOKEN\": \"<GitLab personal access token, api scope>\" }\n")
	b.WriteString("    }\n")
	b.WriteString("  }\n")
	b.WriteString("}\n")
	b.WriteString("```\n\n")
	b.WriteString("Without Docker: use `npx` as `command` with `args` `[\"-y\", \"@jmrp.io/gitlab-mcp-server\"]`, `uvx` with `args` `[\"jmrplens-gitlab-mcp-server\"]`, or `dnx` (the .NET 10 SDK's tool runner) with `args` `[\"gitlab-mcp-server\"]`, keeping the same `env`. All three fetch a prebuilt binary for the platform and need no Node, Python or .NET project of their own; arguments meant for the server go after `--` with `dnx`.\n\n")
	b.WriteString("Native binary instead: download the release asset for the user's OS and architecture (`gitlab-mcp-server-<os>-<arch>`, with `.exe` on Windows) from the Releases page, then use its path as `command` with no `args` and the same `env`.\n\n")
	b.WriteString("Claude Code (CLI): the registration command never carries the token. Docker: export `GITLAB_TOKEN` in the shell that launches the client, then `claude mcp add gitlab --transport stdio -- docker run -i --rm -e GITLAB_TOKEN ghcr.io/jmrplens/gitlab-mcp-server:latest`, where `-e GITLAB_TOKEN` with no value forwards the variable from the environment Claude Code hands `docker`. Native binary: write `GITLAB_TOKEN=<token>` to `~/.gitlab-mcp-server.env`, which the server reads for values its environment does not already carry, then `claude mcp add gitlab -- gitlab-mcp-server`. Do not suggest `--env GITLAB_TOKEN=<token>`: a shell expands before exec, so the value lands in the process arguments either way, and `claude mcp add` persists whatever it is given into its own configuration file.\n\n")
	b.WriteString("One Docker caveat, for images tagged v2.7.5 or earlier only: those default to HTTP and hang at `initialize` when a client speaks stdio to them. Append `--http=false` after the image name for such a tag. Later images infer the transport from stdin, so `docker run -i` is enough and no extra argument is needed.\n\n")
	b.WriteString("Nothing installed at all: https://mcp.jmrp.io/gitlab is a public instance of this server, fixed to https://gitlab.com and serving the default dynamic surface over stateless streamable HTTP. An OAuth-capable client needs no header and discovers the authorization server from the RFC 9728 challenge; any other client sends a GitLab.com token as `Authorization: Bearer <token>`, verified per request and never stored. It is one person's personal service with no SLA, so deploy your own for anything that matters.\n\n")
	fmt.Fprintf(&b, "The exact config-file path and entry for each client (VS Code with GitHub Copilot, Claude Code, Claude Desktop, Cursor, OpenAI Codex CLI, Gemini CLI, LM Studio, mcp-remote, GitLab Duo Agent Platform, Windsurf, JetBrains, Zed, Kiro, OpenCode, Cline, Continue; stdio / HTTP / OAuth) are on [the MCP clients page](%s).\n\n",
		sitePage(clientsPage))

	b.WriteString("Running the binary by hand:\n\n")
	b.WriteString("- Without both `GITLAB_URL` and `GITLAB_TOKEN`, and with a terminal attached, the server prints what it needs on stderr and waits for Enter rather than starting a session it cannot serve. An MCP client never reaches that screen, because a client connects pipes rather than a terminal.\n")
	b.WriteString("- Keeping the token out of client config: put `GITLAB_URL` and `GITLAB_TOKEN` in `~/.gitlab-mcp-server.env`, or in the one file `GITLAB_MCP_ENV_FILE` names (give it an absolute path). Precedence, highest first: the process environment, then `GITLAB_MCP_ENV_FILE`, then the home file. A `.env` in the working directory is deliberately not loaded, only reported at WARN with the keys it wanted to set.\n")
	b.WriteString("- Updating: use whichever channel installed it. The server never replaces its own binary.\n\n")

	b.WriteString("Configuration (environment variables, stdio mode). Settings this project defines are read as GITLAB_MCP_<NAME> and under no other spelling; the older bare spellings were removed in 3.1.0, and one still set is named at startup, where GITLAB_READ_ONLY, GITLAB_SAFE_MODE and EXCLUDE_TOOLS refuse the start:\n\n")
	fmt.Fprintf(&b, "- GITLAB_URL: GitLab instance URL (default: `%s`; set for self-managed instances)\n", config.DefaultGitLabURL)
	b.WriteString("- GITLAB_TOKEN: Personal Access Token (required)\n")
	b.WriteString("- GITLAB_MCP_SKIP_TLS_VERIFY: Skip TLS verification for self-signed certs (default: false)\n")
	b.WriteString("- GITLAB_MCP_TOOL_SURFACE: Canonical catalog selector: dynamic (default), meta, individual\n")
	b.WriteString("- GITLAB_MCP_CAPABILITY_SURFACE: Use minimal with dynamic mode when startup context must be tiny (minimal also drops resource subscriptions)\n")
	b.WriteString("- GITLAB_MCP_READ_ONLY: Remove mutating operations per action; reads keep working (default: false)\n")
	b.WriteString("- GITLAB_MCP_SAFE_MODE: Answer a mutating action with a JSON preview naming it instead of running it; reads keep working (default: false). GITLAB_MCP_READ_ONLY takes precedence\n")
	b.WriteString("- GITLAB_MCP_TIER: Licensing tier (free/ce, premium, ultimate); unset detects it from the plan GitLab 19.6 and later report to every token, then from the instance license, then from the plans of the namespaces the token administers, then from the plans of the groups the token is a member of (on GitLab.com and on an enterprise instance from 18.11), falling back to free. Premium/Ultimate enable enterprise tools; GitLab.com Enterprise also exposes Orbit Knowledge Graph tools\n")
	b.WriteString("- GITLAB_MCP_LOG_LEVEL: debug, info (default), warn, error. Logs go to stderr; stdout carries nothing but JSON-RPC\n")
	b.WriteString("- GITLAB_MCP_ENV_FILE: One dotenv file to load besides `~/.gitlab-mcp-server.env`; give an absolute path\n\n")

	b.WriteString("Tool domains:\n\n")
	b.WriteString(strings.Join(domains, ", "))
	b.WriteString(".\n\n")

	b.WriteString("Dynamic toolset (default mode):\n\n")
	b.WriteString("When GITLAB_MCP_TOOL_SURFACE is unset or set to dynamic, the server exposes only gitlab_find_action and gitlab_execute_action while keeping the same canonical GitLab action catalog. Models should find an action with its exact schema, then execute the canonical domain.action ID returned by find. Set GITLAB_MCP_TOOL_SURFACE=meta to use consolidated domain meta-tools instead.\n\n")
	for _, t := range catalog.Dynamic {
		desc := firstSentence(t.Description)
		desc = truncateRunes(desc, 80)
		fmt.Fprintf(&b, llmsSummaryItemFormat, t.Name, desc)
	}
	b.WriteString("\n")

	b.WriteString("Meta-tool overview:\n\n")
	fmt.Fprintf(&b, "When GITLAB_MCP_TOOL_SURFACE=meta, %d domain meta-tools are registered instead of\n", len(catalog.MetaBase))
	fmt.Fprintf(&b, "up to %d individual tools. Enterprise/Premium entries register %d meta-tools on self-managed GitLab,\n", len(catalog.Individual), len(catalog.MetaEnterprise))
	fmt.Fprintf(&b, "and %d on GitLab.com, where gitlab_orbit holds GitLab.com's Orbit actions. Each meta-tool groups related operations under a single\n", len(catalog.MetaGitLabComEnterprise))
	b.WriteString("tool with an \"action\" parameter. Key meta-tools:\n\n")
	for _, t := range catalog.MetaBase {
		desc := firstSentence(toolutil.StripMetaToolDescriptionPrefix(t.Description))
		desc = truncateRunes(desc, 80)
		fmt.Fprintf(&b, llmsSummaryItemFormat, t.Name, desc)
	}
	b.WriteString("\n")

	b.WriteString("Resources:\n\n")
	fmt.Fprintf(&b, "%d read-only resources (26 resource kinds are subscribable, subscriptions/listen on protocol 2026-07-28, resources/subscribe on stateful sessions; change detection honored by polling):\n\n", resourceCount)
	for _, r := range catalog.Resources {
		fmt.Fprintf(&b, llmsSummaryItemFormat, r.URI, r.Name)
	}
	for _, r := range catalog.ResourceTemplates {
		fmt.Fprintf(&b, llmsSummaryItemFormat, r.URITemplate, r.Name)
	}
	b.WriteString("\n")

	b.WriteString("Prompts:\n\n")
	fmt.Fprintf(&b, "%d prompts:\n\n", len(catalog.Prompts))
	for _, p := range catalog.Prompts {
		desc := firstSentence(p.Description)
		desc = truncateRunes(desc, 80)
		fmt.Fprintf(&b, llmsSummaryItemFormat, p.Name, desc)
	}
	b.WriteString("\n")

	b.WriteString("## Documentation\n\n")
	writeLLMSLink(&b, "Documentation site index", siteBaseURL+llmsFileName, "Index of every published documentation page, which is what the documentation domain serves at /llms.txt")
	writeLLMSLink(&b, "Spanish documentation index", siteBaseURL+"es/"+llmsFileName, "The same documentation in Spanish, page for page")
	writeLLMSLink(&b, "Getting started", sitePage("getting-started/"), "Installation and first-run guide")
	writeLLMSLink(&b, "Installation", sitePage("install/overview/"), "Every install channel with its exact command, and how each one upgrades")
	writeLLMSLink(&b, "MCP clients", sitePage(clientsPage), "Config-file path and entry for each MCP client, over stdio, HTTP and OAuth")
	writeLLMSLink(&b, "Claude Desktop extension", sitePage("claude-desktop/"), "One-click .mcpb install for Claude Desktop (macOS universal, Windows x64, Linux x64 and arm64)")
	writeLLMSLink(&b, "Configuration", sitePage("configuration/"), "Full configuration reference")
	writeLLMSLink(&b, "Environment variables", sitePage("reference/environment/"), "Environment variable reference")
	writeLLMSLink(&b, "HTTP server mode", sitePage("operations/http-server/"), "Remote MCP transport setup")
	writeLLMSLink(&b, "Security model", sitePage("operations/security/"), "Authentication, read-only mode, safe mode, and security controls")
	writeLLMSLink(&b, "Resource subscriptions", sitePage("capabilities/subscriptions/"), "resources/subscribe by polling: 26 subscribable kinds, cadence, lifetime, limits")
	writeLLMSLink(&b, "Privacy policy", "PRIVACY.md", "No telemetry; data flows only to the configured GitLab instance")

	b.WriteString("\n## Tool References\n\n")
	writeLLMSLink(&b, "Dynamic tools", sitePage("tools/dynamic-tools/"), "Low-token find/execute mode and usage pattern")
	writeLLMSLink(&b, "Meta-tools", sitePage("tools/meta-tools/"), "Consolidated domain meta-tool action reference")
	writeLLMSLink(&b, "All tools", sitePage("reference/tools/"), "Per-domain tool reference generated from the action catalog, one page per catalog group")
	writeLLMSLink(&b, "Resources", sitePage("tools/resources-prompts/#what-are-mcp-resources"), "Read-only MCP resource reference")
	writeLLMSLink(&b, "Prompts", sitePage("tools/resources-prompts/#what-are-mcp-prompts"), "Reusable MCP prompt templates")

	b.WriteString("\n## Optional\n\n")
	sized := func(name, note string) string {
		return fmt.Sprintf("%s. %s", describeSize(referenceSizeBytes[name]), note)
	}
	writeLLMSLink(&b, "Medium LLM reference", siteBaseURL+llmsMediumFileName,
		sized(llmsMediumFileName, "Every tool and action with its description, without the per-action JSON schemas. The largest of these that still loads into a context window"))
	writeLLMSLink(&b, "Meta-tools reference", siteBaseURL+llmsFullMetaFileName,
		sized(llmsFullMetaFileName, "Full schemas for the dynamic and meta-tool surfaces only"))
	writeLLMSLink(&b, "Individual tools reference", siteBaseURL+llmsFullIndividualFileName,
		sized(llmsFullIndividualFileName, "Full schemas for the one-tool-per-operation surface only"))
	writeLLMSLink(&b, "Resources and prompts reference", siteBaseURL+llmsFullCapabilityFileName,
		sized(llmsFullCapabilityFileName, "MCP resource and prompt definitions only"))
	writeLLMSLink(&b, "Full LLM reference", siteBaseURL+llmsFullFileName,
		sized(llmsFullFileName, "The three splits above concatenated. Past every current context window, so search or retrieve inside it rather than loading it; if you want one surface, take its split instead"))
	writeLLMSLink(&b, "Architecture", sitePage("architecture/"), "Internal architecture and catalog-first runtime overview")
	writeLLMSLink(&b, "Output format", sitePage("reference/output-format/"), "Markdown and structured output conventions")
	writeLLMSLink(&b, "Troubleshooting", sitePage("operations/troubleshooting/"), "Common setup and runtime issues")
	writeLLMSLink(&b, "Evaluation results", "docs/development/testing/model-results.md", "Surface evaluation summaries for model behavior")

	content := b.String()
	if err := validateLLMSTxt(content); err != nil {
		return fmt.Errorf("validate llms.txt: %w", err)
	}
	if err := writeGeneratedFile(llmsFileName, content, checkOnly); err != nil {
		return fmt.Errorf("write llms.txt: %w", err)
	}
	return nil
}

// writeLLMSLink emits one llms.txt file-list entry, resolving repository-relative
// targets to absolute blob URLs. Targets that are already absolute are emitted
// verbatim.
func writeLLMSLink(b *strings.Builder, label, target, description string) {
	fmt.Fprintf(b, "- [%s](%s): %s\n", label, absoluteLLMSTarget(target), description)
}

// describeSize renders a generated file's size the way a consumer decides
// whether to fetch it: a human size plus a token estimate.
//
// Four bytes per token is the usual English approximation, and is enough for
// the only decision it informs. The precision that matters is the order of
// magnitude: llms-full.txt is not near a context-window boundary, it is an
// order past every one of them, and an index that omits the number invites a
// model to try loading it anyway.
func describeSize(bytes int) string {
	if bytes <= 0 {
		return "size unknown"
	}
	size := fmt.Sprintf("%d KB", (bytes+512)/1024)
	if bytes >= 1024*1024 {
		size = fmt.Sprintf("%.1f MB", float64(bytes)/(1024*1024))
	}
	tokens := float64(bytes) / 4
	if tokens >= 1_000_000 {
		return fmt.Sprintf("%s, ~%.1fM tokens", size, tokens/1_000_000)
	}
	return fmt.Sprintf("%s, ~%dk tokens", size, int(tokens+500)/1000)
}

// sitePage is the address of a documentation site page. path is the page's
// slug with the trailing slash the site serves it at, followed by an anchor
// when the link means one section of the page.
func sitePage(path string) string {
	return siteBaseURL + path
}

// absoluteLLMSTarget resolves a llms.txt link target to an absolute URL.
func absoluteLLMSTarget(target string) string {
	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		return target
	}
	return repoBlobBaseURL + target
}

func validateLLMSTxt(content string) error {
	// strings.Split never returns an empty slice for a non-empty separator, so
	// lines[0] always exists and an empty document arrives here as "". And a
	// line that starts with "# " cannot also start with "##", so the H1 prefix
	// is the whole level check.
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if strings.TrimSpace(lines[0]) == "" {
		return errors.New("missing H1 title")
	}
	if !strings.HasPrefix(strings.TrimSpace(lines[0]), "# ") {
		return fmt.Errorf("first line must be an H1 title, got %q", lines[0])
	}

	state := llmsTxtValidationState{}
	for index, rawLine := range lines[1:] {
		lineNumber := index + 2
		line := strings.TrimSpace(rawLine)
		if err := state.validateLine(lineNumber, line); err != nil {
			return err
		}
	}
	if !state.foundSummary {
		return errors.New("missing blockquote summary")
	}
	if state.inFileListSection && !state.sectionHasLink {
		return fmt.Errorf("section %q has no file links", state.currentSection)
	}
	return nil
}

type llmsTxtValidationState struct {
	foundSummary      bool
	inFileListSection bool
	currentSection    string
	sectionHasLink    bool
}

func (s *llmsTxtValidationState) validateLine(lineNumber int, line string) error {
	if line == "" {
		return nil
	}
	if strings.HasPrefix(line, "#") {
		return s.validateHeading(lineNumber, line)
	}
	if !s.inFileListSection {
		if strings.HasPrefix(line, ">") {
			s.foundSummary = true
		}
		return nil
	}
	if err := validateLLMSFileListItem(line); err != nil {
		return fmt.Errorf("line %d: %w", lineNumber, err)
	}
	s.sectionHasLink = true
	return nil
}

func (s *llmsTxtValidationState) validateHeading(lineNumber int, line string) error {
	// Every heading that is not an H2 is refused here, "###" among them: a line
	// starting with "## " cannot also start with "###", so a second prefix test
	// for the H3 case could decide nothing either way.
	if !strings.HasPrefix(line, "## ") {
		return fmt.Errorf("line %d: llms.txt only allows H1 plus H2 file-list sections", lineNumber)
	}
	if s.inFileListSection && !s.sectionHasLink {
		return fmt.Errorf("section %q has no file links", s.currentSection)
	}
	s.currentSection = strings.TrimSpace(strings.TrimPrefix(line, "## "))
	if s.currentSection == "" {
		return fmt.Errorf("line %d: H2 section title is empty", lineNumber)
	}
	s.inFileListSection = true
	s.sectionHasLink = false
	return nil
}

func validateLLMSFileListItem(line string) error {
	if !strings.HasPrefix(line, "- [") {
		return fmt.Errorf("file-list entries must start with a markdown link, got %q", line)
	}
	closeLabel := strings.Index(line, "](")
	if closeLabel <= len("- [") {
		return fmt.Errorf("file-list entry is missing markdown link label, got %q", line)
	}
	urlStart := closeLabel + len("](")
	urlEnd := strings.Index(line[urlStart:], ")")
	if urlEnd < 0 {
		return fmt.Errorf("file-list entry is missing markdown link target, got %q", line)
	}
	url := strings.TrimSpace(line[urlStart : urlStart+urlEnd])
	if url == "" {
		return fmt.Errorf("file-list entry has empty markdown link target, got %q", line)
	}
	// llms.txt is served from the docs domain, where a repository-relative target
	// resolves against that host and 404s. Absolute URLs are the only form that
	// works for every consumer, so reject anything else at generation time.
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return fmt.Errorf("file-list entry target must be an absolute URL, got %q", url)
	}
	remainder := strings.TrimSpace(line[urlStart+urlEnd+1:])
	if remainder != "" && !strings.HasPrefix(remainder, ":") {
		return fmt.Errorf("file-list entry notes must follow ':' after the markdown link, got %q", line)
	}
	return nil
}

func validateLLMSFullTxt(content string) error {
	// lines[0] always exists, for the reason validateLLMSTxt states.
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if !strings.HasPrefix(strings.TrimSpace(lines[0]), "# ") {
		return errors.New("missing H1 title")
	}
	for _, section := range []string{"## Dynamic Toolset", "## Meta-Tools", "## Individual Tools", "## Resources", "## Prompts"} {
		if !strings.Contains(content, section+"\n") {
			return fmt.Errorf("missing %q section", section)
		}
	}
	return nil
}

// generatedFile pairs a generated file name with its rendered content, so the
// whole set can be sized before any of it is written.
type generatedFile struct {
	name    string
	content string
}

// referenceSizes maps each rendered file to its size in bytes.
func referenceSizes(files []generatedFile) map[string]int {
	sizes := make(map[string]int, len(files))
	for _, file := range files {
		sizes[file.name] = len(file.content)
	}
	return sizes
}

// buildLLMSReferenceFiles renders llms-full.txt and its four companions.
func buildLLMSReferenceFiles(version string, catalog llmsCatalog) ([]generatedFile, error) {
	full, err := buildLLMSFullTxt(version, catalog)
	if err != nil {
		return nil, err
	}
	resourceCount := len(catalog.Resources) + len(catalog.ResourceTemplates)
	return append([]generatedFile{full}, buildLLMSCompanions(version, catalog, resourceCount)...), nil
}

// buildLLMSFullTxt renders the detailed llms-full.txt with tool schemas.
func buildLLMSFullTxt(version string, catalog llmsCatalog) (generatedFile, error) {
	var b strings.Builder
	// Must match the count in writeLLMSTxt exactly. These two files are the
	// project's most AI-facing artifacts, and a disagreement between them
	// propagates a wrong number into model answers.
	resourceCount := len(catalog.Resources) + len(catalog.ResourceTemplates)

	b.WriteString("# gitlab-mcp-server. Full Reference\n\n")
	fmt.Fprintf(&b, "> Version %s | up to %d tools | %d base meta-tools; %d self-managed enterprise meta-tools; %d GitLab.com Enterprise meta-tools | %d dynamic tools | %d resources | %d prompts\n\n",
		version, len(catalog.Individual), len(catalog.MetaBase), len(catalog.MetaEnterprise), len(catalog.MetaGitLabComEnterprise), len(catalog.Dynamic), resourceCount, len(catalog.Prompts))

	writeLLMSFullDynamicTools(&b, catalog.Dynamic)
	writeLLMSFullMetaTools(&b, catalog)
	writeLLMSFullIndividualTools(&b, catalog)

	writeLLMSFullResources(&b, catalog, resourceCount)
	writeLLMSFullPrompts(&b, catalog.Prompts)

	content := b.String()
	if err := validateFullText(content); err != nil {
		return generatedFile{}, fmt.Errorf("validate llms-full.txt: %w", err)
	}
	return generatedFile{name: llmsFullFileName, content: content}, nil
}

// validateFullText is [validateLLMSFullTxt] behind a seam. Every section that
// validator demands is written whatever the catalog holds, so no content
// reaches its failing arm; a test swaps it to drive the refusal through
// buildLLMSFullTxt, buildLLMSReferenceFiles and run.
var validateFullText = validateLLMSFullTxt

// llmsHeader renders the shared title + one-line summary every companion file
// opens with, so a consumer that fetched only one of them still knows the
// version and the shape of the surface it is reading.
func llmsHeader(b *strings.Builder, version, subtitle string, catalog llmsCatalog, resourceCount int) {
	fmt.Fprintf(b, "# gitlab-mcp-server. %s\n\n", subtitle)
	fmt.Fprintf(b, "> Version %s | up to %d tools | %d base meta-tools; %d self-managed enterprise meta-tools; %d GitLab.com Enterprise meta-tools | %d dynamic tools | %d resources | %d prompts\n\n",
		version, len(catalog.Individual), len(catalog.MetaBase), len(catalog.MetaEnterprise),
		len(catalog.MetaGitLabComEnterprise), len(catalog.Dynamic), resourceCount, len(catalog.Prompts))
}

// buildLLMSCompanions renders the loadable medium reference and the three
// per-section splits of llms-full.txt.
func buildLLMSCompanions(version string, catalog llmsCatalog, resourceCount int) []generatedFile {
	files := []struct {
		name  string
		build func(*strings.Builder)
	}{
		{llmsMediumFileName, func(b *strings.Builder) {
			llmsHeader(b, version, "Medium Reference", catalog, resourceCount)
			b.WriteString("Every tool and action with its description, without the per-action JSON schemas.\n")
			fmt.Fprintf(b, "Fetch the exact schema for one action from `gitlab://tools/{id}`, or read %s for the complete schemas.\n\n", llmsFullFileName)
			writeLLMSFullDynamicTools(b, catalog.Dynamic)
			writeLLMSMediumMetaTools(b, catalog)
			writeLLMSMediumIndividualTools(b, catalog)
			writeLLMSFullResources(b, catalog, resourceCount)
			writeLLMSFullPrompts(b, catalog.Prompts)
		}},
		{llmsFullMetaFileName, func(b *strings.Builder) {
			llmsHeader(b, version, "Meta-Tools Reference", catalog, resourceCount)
			writeLLMSFullDynamicTools(b, catalog.Dynamic)
			writeLLMSFullMetaTools(b, catalog)
		}},
		{llmsFullIndividualFileName, func(b *strings.Builder) {
			llmsHeader(b, version, "Individual Tools Reference", catalog, resourceCount)
			writeLLMSFullIndividualTools(b, catalog)
		}},
		{llmsFullCapabilityFileName, func(b *strings.Builder) {
			llmsHeader(b, version, "Resources and Prompts Reference", catalog, resourceCount)
			writeLLMSFullResources(b, catalog, resourceCount)
			writeLLMSFullPrompts(b, catalog.Prompts)
		}},
	}

	rendered := make([]generatedFile, 0, len(files))
	for _, f := range files {
		var b strings.Builder
		f.build(&b)
		rendered = append(rendered, generatedFile{name: f.name, content: b.String()})
	}
	return rendered
}

// writeLLMSMediumMetaTools lists each meta-tool with its description and the
// actions it routes, but omits the per-action schemas — that omission is what
// takes the file from ~750K tokens to something a model can hold.
func writeLLMSMediumMetaTools(b *strings.Builder, catalog llmsCatalog) {
	b.WriteString("## Meta-Tools\n\n")
	b.WriteString("Enabled with `GITLAB_MCP_TOOL_SURFACE=meta`. Each groups related operations under a single tool with an `action` parameter.\n\n")
	all := append([]*mcp.Tool{}, catalog.MetaBase...)
	all = append(all, enterpriseOnlyMetaTools(catalog.MetaBase, catalog.MetaGitLabComEnterprise)...)
	for _, tool := range all {
		fmt.Fprintf(b, fmtH3, tool.Name)
		if tool.Title != "" {
			fmt.Fprintf(b, llmsBoldTitleFormat, tool.Title)
		}
		b.WriteString(firstSentence(toolutil.StripMetaToolDescriptionPrefix(tool.Description)))
		b.WriteString("\n\n")
		if routes, ok := catalog.MetaRoutes[tool.Name]; ok {
			fmt.Fprintf(b, "Actions (%d): %s\n\n", len(routes), strings.Join(sortedActionNames(routes), ", "))
		}
		if routes := catalog.MetaSelfManagedOnlyRoutes[tool.Name]; len(routes) > 0 {
			fmt.Fprintf(b, "On a self-managed or Dedicated instance instead (%d): %s\n\n", len(routes), strings.Join(sortedActionNames(routes), ", "))
		}
	}
}

// writeLLMSMediumIndividualTools lists the individual surface as one line per
// tool, which is enough to know an operation exists and what it is called.
func writeLLMSMediumIndividualTools(b *strings.Builder, catalog llmsCatalog) {
	b.WriteString("## Individual Tools\n\n")
	fmt.Fprintf(b, "Enabled with `GITLAB_MCP_TOOL_SURFACE=individual`: %d tools, one per operation.\n\n", len(catalog.Individual))
	for _, tool := range catalog.Individual {
		desc := truncateRunes(firstSentence(tool.Description), 160)
		fmt.Fprintf(b, llmsSummaryItemFormat, tool.Name, desc)
	}
	b.WriteString("\n")
	if len(catalog.IndividualSelfManagedOnly) > 0 {
		b.WriteString("Registered on a self-managed or Dedicated Enterprise/Premium instance and not on GitLab.com:\n\n")
		for _, tool := range catalog.IndividualSelfManagedOnly {
			desc := truncateRunes(firstSentence(tool.Description), 160)
			fmt.Fprintf(b, llmsSummaryItemFormat, tool.Name, desc)
		}
		b.WriteString("\n")
	}
}

func writeLLMSFullMetaTools(b *strings.Builder, catalog llmsCatalog) {
	b.WriteString("## Meta-Tools\n\n")
	b.WriteString("Meta-tools are enabled with `GITLAB_MCP_TOOL_SURFACE=meta`. Each groups related\n")
	b.WriteString("operations under a single tool with an `action` parameter.\n\n")
	for _, tool := range catalog.MetaBase {
		writeLLMSFullMetaTool(b, tool, catalog.MetaRoutes)
	}
	writeLLMSFullEnterpriseOnlyMetaTools(b, catalog)
	writeLLMSFullSelfManagedOnlyMetaRoutes(b, catalog)
}

func writeLLMSFullEnterpriseOnlyMetaTools(b *strings.Builder, catalog llmsCatalog) {
	enterpriseOnly := enterpriseOnlyMetaTools(catalog.MetaBase, catalog.MetaGitLabComEnterprise)
	if len(enterpriseOnly) == 0 {
		return
	}
	b.WriteString("## Enterprise-Only Meta-Tools\n\n")
	fmt.Fprintf(b, "These %d tools require GITLAB_MCP_TIER=premium or GITLAB_MCP_TIER=ultimate (or a detected Premium/Ultimate instance plan, license, namespace plan or group the token is a member of). Actions served only on GitLab.com, Orbit's reads and its group and user writes among them, also require GITLAB_URL=%s, and Orbit's administrator writes are served only on a self-managed or Dedicated instance.\n\n", len(enterpriseOnly), config.DefaultGitLabURL)
	for _, tool := range enterpriseOnly {
		writeLLMSFullMetaTool(b, tool, catalog.MetaRoutes)
	}
}

func enterpriseOnlyMetaTools(baseTools, gitLabComTools []*mcp.Tool) []*mcp.Tool {
	baseNames := make(map[string]bool, len(baseTools))
	for _, tool := range baseTools {
		baseNames[tool.Name] = true
	}
	enterpriseOnly := make([]*mcp.Tool, 0)
	for _, tool := range gitLabComTools {
		if !baseNames[tool.Name] {
			enterpriseOnly = append(enterpriseOnly, tool)
		}
	}
	return enterpriseOnly
}

// toolsMissingFrom returns the tools of from whose names other does not hold,
// in from's order.
func toolsMissingFrom(from, other []*mcp.Tool) []*mcp.Tool {
	names := make(map[string]bool, len(other))
	for _, tool := range other {
		names[tool.Name] = true
	}
	var missing []*mcp.Tool
	for _, tool := range from {
		if !names[tool.Name] {
			missing = append(missing, tool)
		}
	}
	return missing
}

// routesMissingFrom returns, per meta-tool, the routes of from that other
// does not hold under the same meta-tool, leaving out a meta-tool with none.
func routesMissingFrom(from, other map[string]toolutil.ActionMap) map[string]toolutil.ActionMap {
	missing := make(map[string]toolutil.ActionMap)
	for tool, routes := range from {
		for action, route := range routes {
			if _, held := other[tool][action]; held {
				continue
			}
			if missing[tool] == nil {
				missing[tool] = make(toolutil.ActionMap)
			}
			missing[tool][action] = route
		}
	}
	return missing
}

// sortedActionNames returns the action names of routes in order.
func sortedActionNames(routes toolutil.ActionMap) []string {
	names := make([]string, 0, len(routes))
	for action := range routes {
		names = append(names, action)
	}
	sort.Strings(names)
	return names
}

// writeLLMSFullSelfManagedOnlyMetaRoutes lists, per meta-tool, the actions a
// self-managed or Dedicated Enterprise instance routes and GitLab.com does not,
// with their output schemas, since every other section reads GitLab.com's
// surface.
func writeLLMSFullSelfManagedOnlyMetaRoutes(b *strings.Builder, catalog llmsCatalog) {
	if len(catalog.MetaSelfManagedOnlyRoutes) == 0 {
		return
	}
	toolNames := make([]string, 0, len(catalog.MetaSelfManagedOnlyRoutes))
	for tool := range catalog.MetaSelfManagedOnlyRoutes {
		toolNames = append(toolNames, tool)
	}
	sort.Strings(toolNames)
	b.WriteString("## Self-Managed-Only Meta-Tool Actions\n\n")
	b.WriteString("These actions are routed on a self-managed or Dedicated Enterprise/Premium instance and not on GitLab.com, whose surface the sections above describe.\n\n")
	for _, tool := range toolNames {
		routes := catalog.MetaSelfManagedOnlyRoutes[tool]
		fmt.Fprintf(b, "### %s on a self-managed instance\n\n", tool)
		fmt.Fprintf(b, "Actions (%d): %s\n\n", len(routes), strings.Join(sortedActionNames(routes), ", "))
		writeActionOutputSchemas(b, tool, routes)
	}
}

func writeLLMSFullMetaTool(b *strings.Builder, tool *mcp.Tool, routesByTool map[string]toolutil.ActionMap) {
	fmt.Fprintf(b, fmtH3, tool.Name)
	if tool.Title != "" {
		fmt.Fprintf(b, llmsBoldTitleFormat, tool.Title)
	}
	b.WriteString(tool.Description)
	b.WriteString("\n\n")
	writeAnnotations(b, tool.Annotations)
	b.WriteString("\n")
	if routes, ok := routesByTool[tool.Name]; ok {
		writeActionOutputSchemas(b, tool.Name, routes)
	}
}

func writeLLMSFullIndividualTools(b *strings.Builder, catalog llmsCatalog) {
	b.WriteString("## Individual Tools\n\n")
	fmt.Fprintf(b, "When `GITLAB_MCP_TOOL_SURFACE=individual`, up to %d individual tools are registered on GitLab.com Enterprise/Premium; self-managed Enterprise/Premium registers %d.\n", len(catalog.Individual), len(catalog.IndividualSelfManaged))
	b.WriteString("Grouped by domain:\n\n")
	for _, domain := range sortedDomains(catalog.Individual) {
		domainTools := groupByDomain(catalog.Individual)[domain]
		fmt.Fprintf(b, "### %s (%d %s)\n\n", domain, len(domainTools), pluralizeTools(len(domainTools)))
		for _, tool := range domainTools {
			writeLLMSFullIndividualTool(b, tool)
		}
	}
	if n := len(catalog.IndividualSelfManagedOnly); n > 0 {
		fmt.Fprintf(b, "### Self-managed only (%d %s)\n\n", n, pluralizeTools(n))
		b.WriteString("Registered on a self-managed or Dedicated Enterprise/Premium instance and not on GitLab.com.\n\n")
		for _, tool := range catalog.IndividualSelfManagedOnly {
			writeLLMSFullIndividualTool(b, tool)
		}
	}
}

// pluralizeTools returns "tool" for a count of one and "tools" otherwise, so
// domain headings read "(1 tool)" rather than "(1 tools)".
func pluralizeTools(n int) string {
	if n == 1 {
		return "tool"
	}
	return "tools"
}

func sortedDomains(mcpTools []*mcp.Tool) []string {
	domainTools := groupByDomain(mcpTools)
	domainNames := make([]string, 0, len(domainTools))
	for domain := range domainTools {
		domainNames = append(domainNames, domain)
	}
	sort.Strings(domainNames)
	return domainNames
}

func writeLLMSFullIndividualTool(b *strings.Builder, tool *mcp.Tool) {
	fmt.Fprintf(b, "#### %s\n\n", tool.Name)
	b.WriteString(compactToolDescription(tool.Description))
	b.WriteString("\n\n")
	writeInputSchema(b, tool.InputSchema)
	writeAnnotations(b, tool.Annotations)
	b.WriteString("\n")
}

func compactToolDescription(description string) string {
	desc := firstParagraph(description)
	if utf8.RuneCountInString(desc) <= maxFullDescRunes {
		return desc
	}
	// The sentence is never empty here, since desc is not
	// (TestFirstSentence_IsNeverEmptyForTextThatHasAny).
	if sentence := firstSentence(desc); utf8.RuneCountInString(sentence) <= maxFullDescRunes {
		return sentence
	}
	return truncateRunes(desc, maxFullDescRunes)
}

func writeLLMSFullDynamicTools(b *strings.Builder, dynamicTools []*mcp.Tool) {
	b.WriteString("## Dynamic Toolset\n\n")
	b.WriteString("Dynamic mode is the default when `GITLAB_MCP_TOOL_SURFACE` is unset or set to `dynamic`. It exposes `gitlab_find_action` and `gitlab_execute_action` over the same canonical action catalog used by the meta-tool catalog. Models should find candidate actions with exact input schemas and safety metadata, then execute the canonical `domain.action` ID. Set `GITLAB_MCP_TOOL_SURFACE=meta` to use consolidated domain meta-tools instead.\n\n")
	for _, tool := range dynamicTools {
		fmt.Fprintf(b, fmtH3, tool.Name)
		if tool.Title != "" {
			fmt.Fprintf(b, llmsBoldTitleFormat, tool.Title)
		}
		b.WriteString(tool.Description)
		b.WriteString("\n\n")
		writeInputSchema(b, tool.InputSchema)
		writeAnnotations(b, tool.Annotations)
		b.WriteString("\n")
	}
}

func writeLLMSFullResources(b *strings.Builder, catalog llmsCatalog, resourceCount int) {
	b.WriteString("## Resources\n\n")
	fmt.Fprintf(b, "%d resources: read-only GitLab data (projects, pipelines, issues, merge requests, files, and more), five static workflow guides, and server metadata (the gitlab://tools manifest). 26 resource kinds are subscribable. Subscriptions/listen on protocol 2026-07-28, resources/subscribe on stateful sessions: the server polls them and sends notifications/resources/updated on change.\n\n", resourceCount)
	for _, resource := range catalog.Resources {
		writeLLMSResource(b, resource.Name, resource.URI, "URI", resource.MIMEType, resource.Description)
	}
	for _, template := range catalog.ResourceTemplates {
		writeLLMSResource(b, template.Name, template.URITemplate, "URI Template", template.MIMEType, template.Description)
	}
}

func writeLLMSResource(b *strings.Builder, name, uri, uriLabel, mimeType, description string) {
	fmt.Fprintf(b, fmtH3, name)
	fmt.Fprintf(b, "- **%s**: `%s`\n", uriLabel, uri)
	if mimeType != "" {
		fmt.Fprintf(b, "- **MIME**: %s\n", mimeType)
	}
	if description != "" {
		fmt.Fprintf(b, "- **Description**: %s\n", description)
	}
	b.WriteString("\n")
}

func writeLLMSFullPrompts(b *strings.Builder, promptDefs []*mcp.Prompt) {
	b.WriteString("## Prompts\n\n")
	fmt.Fprintf(b, "%d prompt templates for AI-assisted GitLab workflows.\n\n", len(promptDefs))
	for _, prompt := range promptDefs {
		fmt.Fprintf(b, fmtH3, prompt.Name)
		if prompt.Description != "" {
			b.WriteString(prompt.Description)
			b.WriteString("\n\n")
		}
		writeLLMSPromptArguments(b, prompt.Arguments)
	}
}

func writeLLMSPromptArguments(b *strings.Builder, arguments []*mcp.PromptArgument) {
	if len(arguments) == 0 {
		return
	}
	b.WriteString("**Arguments:**\n\n")
	for _, argument := range arguments {
		req := ""
		if argument.Required {
			req = " (required)"
		}
		desc := argument.Description
		if desc == "" {
			desc = argument.Name
		}
		fmt.Fprintf(b, "- `%s`%s: %s\n", argument.Name, req, desc)
	}
	b.WriteString("\n")
}

// writeAnnotations writes tool annotation hints to the builder.
func writeAnnotations(b *strings.Builder, ann *mcp.ToolAnnotations) {
	if ann == nil {
		return
	}
	dest := false
	if ann.DestructiveHint != nil {
		dest = *ann.DestructiveHint
	}
	openWorld := true
	if ann.OpenWorldHint != nil {
		openWorld = *ann.OpenWorldHint
	}
	fmt.Fprintf(b, "Annotations: readOnly=%v, destructive=%v, idempotent=%v, openWorld=%v\n",
		ann.ReadOnlyHint, dest, ann.IdempotentHint, openWorld)
}

// writeActionOutputSchemas writes a per-action output schema summary for a meta-tool.
func writeActionOutputSchemas(b *strings.Builder, _ string, routes toolutil.ActionMap) {
	if len(routes) == 0 {
		return
	}
	names := make([]string, 0, len(routes))
	for name, route := range routes {
		if route.OutputSchema != nil {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return
	}
	sort.Strings(names)

	b.WriteString("**Action Output Schemas:**\n\n")
	for _, name := range names {
		schema := routes[name].OutputSchema
		data, err := json.Marshal(schema)
		if err != nil {
			continue
		}
		fmt.Fprintf(b, "<details><summary>%s</summary>\n\n```json\n%s\n```\n\n</details>\n\n", name, data)
	}
}

// writeInputSchema writes a compact representation of the tool's input schema.
func writeInputSchema(b *strings.Builder, schema any) {
	schemaMap, ok := schema.(map[string]any)
	if !ok {
		return
	}
	props, ok := schemaMap["properties"].(map[string]any)
	if !ok || len(props) == 0 {
		return
	}

	required := map[string]bool{}
	if reqList, isSlice := schemaMap["required"].([]any); isSlice {
		for _, r := range reqList {
			if s, isStr := r.(string); isStr {
				required[s] = true
			}
		}
	}

	b.WriteString("**Parameters:**\n\n")
	names := make([]string, 0, len(props))
	for name := range props {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		prop, isMap := props[name].(map[string]any)
		if !isMap {
			continue
		}
		typ := schemaTypeLabel(prop)
		desc, _ := prop["description"].(string)
		desc = strings.TrimSuffix(desc, ",required")
		req := ""
		if required[name] {
			req = " (required)"
		}
		if desc != "" {
			fmt.Fprintf(b, "- `%s` (%s)%s: %s\n", name, typ, req, desc)
		} else {
			fmt.Fprintf(b, "- `%s` (%s)%s\n", name, typ, req)
		}
	}
	b.WriteString("\n")
}

func schemaTypeLabel(schema map[string]any) string {
	types := schemaTypeValues(schema["type"])
	types = removeSchemaType(types, "null")
	if len(types) == 0 {
		if _, ok := schema["items"]; ok {
			return "array"
		}
		if _, ok := schema["properties"]; ok {
			return "object"
		}
		return "any"
	}
	if slices.Contains(types, "array") {
		items, _ := schema["items"].(map[string]any)
		itemType := schemaTypeLabel(items)
		if itemType == "" || itemType == "any" {
			return "array"
		}
		return "array of " + pluralSchemaType(itemType)
	}
	if len(types) == 1 {
		return types[0]
	}
	return strings.Join(types, " or ")
}

func schemaTypeValues(raw any) []string {
	switch value := raw.(type) {
	case string:
		return []string{value}
	case []any:
		values := make([]string, 0, len(value))
		for _, item := range value {
			text, ok := item.(string)
			if ok && strings.TrimSpace(text) != "" {
				values = append(values, text)
			}
		}
		return values
	default:
		return nil
	}
}

func removeSchemaType(types []string, remove string) []string {
	filtered := types[:0]
	for _, typ := range types {
		if typ != remove {
			filtered = append(filtered, typ)
		}
	}
	return filtered
}

func pluralSchemaType(typ string) string {
	if itemType, ok := strings.CutPrefix(typ, "array of "); ok {
		return "arrays of " + itemType
	}
	switch typ {
	case "integer":
		return "integers"
	case "number":
		return "numbers"
	case "string":
		return "strings"
	case "boolean":
		return "booleans"
	case "object":
		return "objects"
	default:
		if strings.Contains(typ, " or ") {
			return "values"
		}
		return typ + "s"
	}
}

// countDomains counts unique domain prefixes from tool names (gitlab_{domain}_*).
func countDomains(tls []*mcp.Tool) int {
	domains := map[string]bool{}
	for _, t := range tls {
		parts := strings.SplitN(t.Name, "_", 3)
		if len(parts) >= 2 {
			domains[parts[1]] = true
		}
	}
	return len(domains)
}

// classifyMetaDomains extracts human-friendly domain names from meta-tool names.
func classifyMetaDomains(metaTools []*mcp.Tool) []string {
	domains := make([]string, 0, len(metaTools))
	for _, t := range metaTools {
		name := strings.TrimPrefix(t.Name, "gitlab_")
		domains = append(domains, capitalizeWords(name))
	}
	sort.Strings(domains)
	return domains
}

// groupByDomain groups tools by their domain prefix.
func groupByDomain(tls []*mcp.Tool) map[string][]*mcp.Tool {
	result := map[string][]*mcp.Tool{}
	for _, t := range tls {
		parts := strings.SplitN(t.Name, "_", 3)
		domain := "other"
		if len(parts) >= 2 {
			domain = parts[1]
		}
		result[domain] = append(result[domain], t)
	}
	return result
}

// capitalizeWords capitalizes domain names for display.
func capitalizeWords(s string) string {
	acronyms := map[string]string{
		"ci":   "CI",
		"mr":   "MR",
		"dora": "DORA",
		"scim": "SCIM",
		"ssh":  "SSH",
		"gpg":  "GPG",
		"api":  "API",
	}
	parts := strings.Split(s, "_")
	for i, p := range parts {
		if v, ok := acronyms[p]; ok {
			parts[i] = v
		} else if p != "" {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}

// truncateRunes truncates s to at most maxRunes runes, appending "..." if truncated.
func truncateRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	var size int
	for range maxRunes {
		_, w := utf8.DecodeRuneInString(s[size:])
		size += w
	}
	return s[:size] + "..."
}

// firstParagraph returns text up to the first blank-line paragraph break (\n\n).
// Used to cut tool descriptions at a natural boundary instead of mid-sentence.
func firstParagraph(s string) string {
	s = strings.TrimSpace(s)
	if before, _, ok := strings.Cut(s, "\n\n"); ok {
		return strings.TrimSpace(before)
	}
	return s
}

// firstSentence returns text up to the first sentence-ending period or newline.
// It skips common abbreviations (e.g., i.e., etc., vs.) to avoid false splits.
func firstSentence(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if i := findSentenceEnd(s); i >= 0 {
		return s[:i+1]
	}
	return s
}

// abbreviations that should not be treated as sentence boundaries.
var abbreviations = []string{"e.g.", "i.e.", "etc.", "vs.", "approx.", "dept.", "est.", "govt.", "incl."}

// findSentenceEnd returns the index of the first ". " that is NOT part of a
// common abbreviation, or -1 if none found.
func findSentenceEnd(s string) int {
	offset := 0
	for {
		i := strings.Index(s[offset:], ". ")
		if i < 0 {
			return -1
		}
		pos := offset + i
		isAbbrev := false
		for _, abbr := range abbreviations {
			if len(abbr) <= pos+1 && s[pos+1-len(abbr):pos+1] == abbr {
				isAbbrev = true
				break
			}
		}
		if !isAbbrev {
			return pos
		}
		offset = pos + 2
	}
}

// writeGeneratedFile writes or checks generated content in the project root.
// The name is held to the six artifacts this command owns before the path is
// built, so a caller can never address anything else; docgen.WriteOrCheck
// decides everything after that: the mode, the line-ending-agnostic
// comparison and the sentence a stale file is reported with.
func writeGeneratedFile(name, content string, checkOnly bool) error {
	if !isGeneratedLLMSFile(name) {
		return fmt.Errorf("unexpected generated file %q", name)
	}
	dir, err := mcpsurface.ProjectRoot()
	if err != nil {
		return err
	}
	return docgen.WriteOrCheck(filepath.Join(dir, name), []byte(content), checkOnly, "go run ./cmd/gen_llms/")
}

func isGeneratedLLMSFile(name string) bool {
	switch name {
	case llmsFileName, llmsFullFileName, llmsMediumFileName,
		llmsFullMetaFileName, llmsFullIndividualFileName, llmsFullCapabilityFileName:
		return true
	default:
		return false
	}
}
