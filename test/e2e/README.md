# End-to-End Tests

E2E tests validate the full MCP server against a real GitLab instance by driving the real `cmd/server` binary. Build tag: `e2e`.

There are six modules, answering different questions:

| Module               | Build tag      | Needs GitLab | What it covers                                                                                                                                |
| -------------------- | -------------- | ------------ | --------------------------------------------------------------------------------------------------------------------------------------------- |
| `test/e2e/gitlab`    | `e2e`          | yes          | Tool behaviour: the real binary over stdio, one package per runtime (`common`, `ce`, `ee`), coverage recorded from what the server dispatched |
| `test/e2e/docs`      | `e2e`          | yes (Docker) | That the shell blocks the documentation marks with `run` work as a reader types them, in a container against the Docker GitLab                |
| `test/e2e/http`      | `httpe2e`      | no           | The HTTP transport itself: cross-origin, preflight, auth modes, rate limiting, and the documented proxies and balancers (Docker)              |
| `test/e2e/stdio`     | `stdioe2e`     | no           | The stdio transport: pipes, process lifetime, exit status, environment configuration                                                          |
| `test/e2e/orbit`     | `orbitlive`    | gitlab.com   | The Knowledge Graph API, its fifteen read-only actions                                                                                        |
| `test/e2e/collector` | `collectore2e` | no           | That a real OpenTelemetry Collector accepts and parses what this server exports (Docker)                                                      |

Each tag has to be listed in `GO_ANALYSIS_TAGS` in the Makefile and in `e2eTags` in `cmd/gen_testing_docs`, or the module is invisible to `go vet`, to `golangci-lint` and to the generated test metrics. A file behind a tag nothing names is analysed by nothing.

Those five tags are the whole list. Every file under `test/e2e/gitlab` and `test/e2e/internal` carries `e2e` alone, with two exceptions: the package `doc.go` files carry no constraint, and the harness's race seam pair (`server_race.go` and `server_norace.go`) carries `e2e && race` and `e2e && !race`, of which a run sees the half its race setting selects. So one compile and one analysis run see all of them, and the runtime a test needs is decided by the package it is in rather than by a tag. The suite this replaced used to be two halves behind a second tag that excluded each other, which meant a single run could only see one half and the Enterprise one needed a compile step and an analysis pass of its own; that half was ported to `test/e2e/gitlab/ee` and deleted, and both passes went with it.

## One build, four packages

The four packages that drive the real binary — `test/e2e/gitlab` through the harness, and `test/e2e/http`, `test/e2e/stdio` and `test/e2e/collector` through one of their own — each build `cmd/server` once per process, or drive the build `E2E_SERVER_BINARY` names. Every `make` target that runs one of them stages that build first through `e2e-server-binary` and hands the path over: `make test-e2e-ce` and its siblings for the rebuilt suite, and `make test-e2e-stdio`, `make test-e2e-http` and `make test-e2e-collector` for the three transport modules, which ignored the variable until they were taught to read it and then went on paying for a compile each. Running a module as `go test -tags …` stages nothing, which is what CI does for the two push-triggered ones, so there the compile is still per module. A path that names nothing, a directory, or a file that cannot be executed is refused rather than answered with a build of their own, because a typo would otherwise leave the run testing a binary nobody staged; the refusal names the variable, since the path alone does not say where it came from.

What the variable means is the same in all four packages. How it is resolved is not: the harness reads it through the run's settings, which overlay `.env`, `test/e2e/.env.docker` and `E2E_ENV_FILE` on the process environment, while the three transport modules read the process environment alone. A value written into `.env` therefore reaches the rebuilt suite and not them.

A `go test -race` run refuses the variable outright. The detector instruments the test binary and nothing else, so each of these packages passes `-race` on to the build it does itself through a build-tag seam; a staged binary was almost certainly compiled plainly, and driving it would leave the run watching nothing and reporting no race for that reason. `.github/workflows/race.yml` sets it nowhere, and the modules no longer depend on that staying true.

## HTTP transport module

```bash
make test-e2e-http
```

No GitLab and no credentials: the module builds the binary, starts it with the flags each case needs, and stands up a fake instance for the few behaviours that only appear once GitLab answers — the failure budget is charged when a credential is *rejected*, and deliberately not when the instance is merely unreachable.

It exists because the in-memory suite cannot reach any of this. The handler chain is assembled in `package main`, so a unit test could not import it and a test that reassembled it would be testing its own copy. Most cases in the module correspond to something that shipped broken: a preflight answered `401`, which made `--trusted-origins` useless in a browser; a throttled GitLab reported as an invalid token; an invalid token relayed upstream on every retry; and an `x-mcp-header` annotation carrying a prefix the transport also adds.

A second kind of case pins what the go-sdk this module is built against does with this server's answers today, where that behaviour is a go-sdk defect (`session_not_found_test.go` for the client that starts no new session after a 404). These are meant to fail on a dependency bump, not on a change of ours: the bump that changes the SDK's behaviour fails in its own pull request, with a message naming the go-sdk issue by its URL and every page that has to change with it. A new pin of that kind belongs here or in the stdio module rather than in a unit test, because what it holds is the SDK meeting the real binary. A defect the server works around is the exception, since the binary no longer shows it: the pin of the SDK's own behaviour is then a unit test on a bare SDK server that names the workaround to retire, and this module holds the answer the binary gives with the workaround in place. `result_type_test.go` is what is left of one such case now that go-sdk v1.9.0 labels a result a middleware makes itself: the `resultType` of a rate-limited `tools/call` follows the revision as a served call's does, whoever labels it.

The `TestProxy_*` cases run a real nginx in Docker in front of the server, the way the hosted deployment configures one. That layer is not optional detail: a proxy answering `OPTIONS` itself hides a server that cannot, and a proxy adding its own CORS headers collides with the server's to produce a response `curl` reports as `200` and a browser refuses outright.

The `TestProxyGuide_*` and `TestBalancer_*` cases serve the configurations the documentation prints, read from the pages when the test runs rather than copied into it: nginx, Caddy, Traefik and Apache from the remote deployment guide, its plain-HTTP LAN block, its Cloudflare Tunnel `config.yml` checked by `cloudflared` offline, and the nginx and HAProxy balancers of the guide and of the load balancing page. A block is chosen by the `e2e=<case>` option on its fence, which `internal/testutil/docblocks` reads, and a case changes it only through a table of edits whose counts must match (`applyEdits` in `guide_test.go`), so a page edit is served as printed and an edit to a token a case replaces fails the case. The nginx, Caddy, Traefik and Apache cases hold these rows of the guide's requirement table: the declared host served and an undeclared one refused, a stream delivered as it is written, the credential and instance headers forwarded, one `Access-Control-Allow-Origin` with the server answering the preflight, the metadata at the host root routed, and the header the guide pairs with `--trusted-proxy-header` charging the real client. `TestProxyGuide_CloudflareQuickTunnel` reaches the server through Cloudflare's edge and runs only with `E2E_CLOUDFLARE_QUICK_TUNNEL=true`, on a developer machine: it opens a public address, and it refuses to run on CI. Run it through `make test-e2e-cloudflare-tunnel` (below), which gives it `-timeout 20m` and removes its container after an interrupt or a timeout; a `go test` run by hand that its timeout or an interrupt ends runs no cleanup, and the tunnel's public address stays open until the container its log line names is removed with `docker rm -f`. With the switch set, it fails, never skips, on whatever keeps it from the edge, and a value other than `true` fails it too. It resolves the tunnel's name through `1.1.1.1` and then `1.0.0.1`, asking again for two minutes while the name is answered as missing: Cloudflare publishes the name a moment after `cloudflared` prints it, and `1.1.1.1` caches a name it answered as missing, as the machine's resolver does, for the 60 seconds of `trycloudflare.com`'s negative TTL, so asking again for two minutes outlasts it, and a public resolver keeps the machine's own configuration out of it. Besides the edge forwarding to the server, the credential header and the one `Access-Control-Allow-Origin`, it holds the `CF-Connecting-IP` pairing: a `CF-Connecting-IP` the client wrote is refused at the edge with a `403` and Cloudflare's error 1000, as a run through a tunnel showed, and failures are charged to the address the edge writes, not to `cloudflared`'s.

Every image these cases run is pinned to a minor tag (`cloudflared`, which publishes none, to a release). Without Docker they **skip** rather than model a proxy, unless the job says Docker is expected: with `E2E_HTTP_DOCKER=required`, which the `e2e-http` job of `ci.yml` sets on a runner that has Docker by construction, a case whose image cannot be pulled or whose container does not come up **fails**, so a green job is not one that ran none of them. `race.yml`'s transport job, a release gate, sets `optional` instead: there a case skips, and since `go test` prints nothing the tests of a passing package wrote, each skip appends a line to the file `E2E_HTTP_DOCKER_NOTICES` names, which the step prints under one warning. Unset, as on a developer machine and on the macOS and Windows legs, a case skips; any other value fails it. A container that starts and exits fails its case anywhere: that is the configuration it was given being refused.

### Cloudflare Tunnel cases

```bash
make test-e2e-cloudflare-tunnel
```

This is how to try the tunnel, and the headers Cloudflare's edge passes on, whenever a change touches them. It runs the two `TestProxyGuide_Cloudflare*` cases alone, the guide's `config.yml` checked by `cloudflared` offline and the quick tunnel case through Cloudflare's edge, with `E2E_CLOUDFLARE_QUICK_TUNNEL=true`, `E2E_HTTP_DOCKER=required` and `-timeout 20m`. It needs Docker and the Internet, and for as long as it runs it keeps a public `trycloudflare.com` address open to a server on this machine, so it never runs on CI: with `CI` set the target refuses before it builds or starts anything (decided on issue 1112, 31 October 2026). The case removes its `cloudflared` container when it ends, but an interrupted test binary runs no cleanup, so the target starts the run in a process group of its own, and on an interrupt (`INT`, `TERM` or `HUP`, the last a closed terminal or a dropped SSH session; a second one kills the run) or after any run that fails it removes each container the case named in its `if this run is interrupted: docker rm -f <name>` log line, by that exact name and never by a pattern. It reads the names from the run's own log, `dist/e2e-reports/e2e-cloudflare-tunnel-log-<pid>.json`, where `<pid>` is the recipe shell's process ID, so a run beside it in the same checkout never reads or deletes it, and deletes that log before the run starts. The process group is POSIX job control, so on Windows run the target under WSL. Only this target opens the tunnel: `make test-e2e-http` clears `E2E_CLOUDFLARE_QUICK_TUNNEL`, so a switch left set in the shell skips the case there rather than opening an address that run would not clean up after an interrupt.

## stdio transport module

```bash
make test-e2e-stdio
```

Also no GitLab and no credentials. It builds the binary, starts it with the environment each case needs, and speaks JSON-RPC to it over real pipes.

stdio is this project's primary transport and nothing anywhere drove it until this module existed. The in-memory suite runs in one process, so it has no pipes, no separation of stdout from stderr, no process to exit, and no environment-variable configuration, since HTTP mode takes flags instead. Apart from the go-sdk pin described under the HTTP module (`listen_end_test.go` holds how the SDK ends a listen stream), and `elicitation_declared_version_test.go`, which holds that a session negotiated down to `2025-11-25` is asked through `elicitation/create` now that go-sdk v1.9.0 decides by the negotiated version, every case corresponds to something that shipped broken and was found by hand against a binary: a nil dereference that killed the process on an ordinary eliciting tool call; a keepalive ping that closed the session of any client speaking `2026-07-28` after 45 idle seconds, held in place by a unit test asserting the ping ought to be there; an exit status of 1 on every normal shutdown; and a log stream whose steady state was entirely the SDK's own session chatter.

## Collector module

```bash
make test-e2e-collector
```

No GitLab and no credentials either, but Docker is required: it starts a pinned `otel/opentelemetry-collector-contrib` with an OTLP receiver and file exporters, points the real binary at it, drives traffic, and asserts on the OTLP JSON the collector wrote after parsing what it was sent. Without Docker it **skips**, with the reason, rather than modeling a receiver.

It also holds the worked example under `examples/telemetry/` to the server it documents (`example_test.go`), without bringing the example up. The committed collector configuration runs in a real collector on a Docker network whose backend, under the host name the configuration forwards to, is this module's own file-exporting collector, so all three signals are read back on the far side of it; its own log has to carry the `debug` exporter's batch summaries and no warning, error or fatal line, since that log is the first thing a reader sees. Each authenticator overlay on the telemetry page is read out of the page, merged onto the configuration with a second `--config`, and has to refuse an export with no credential and pass on one sent with the header form the page gives, over gRPC and over HTTP alike, since each overlay protects both receivers and the compose file publishes both ports. `docker compose config` then holds the compose file to the same pipeline: the collector image `collectorImage` pins, the committed file mounted where this module mounts it, the backend service the configuration names, and a server exporting to the collector with the image's `--probe` health check, its interval, timeout, start period and retries equal to the ones the Dockerfile's `HEALTHCHECK` gives. Since CI runs this module only weekly and at release, never on a pull request, Dependabot ignores the collector in `examples/telemetry/compose.yaml`, and its tag moves by hand in the same diff as `collectorImage`.

It exists because every other telemetry test in this repository is graded by code we wrote. The in-process receiver in `test/e2e/http` answers `200` to whatever it is handed and stores the bytes, which is right for the two questions it asks (was the collector credential sent, did anything private leak) and is no evidence that the export is well formed. A malformed protobuf, a resource missing an attribute a backend requires, or a metric whose unit contradicts its name all pass a stub and all ship telemetry an operator cannot use. So this module asserts acceptance and shape, and deliberately repeats none of the credential or privacy assertions.

Unlike the two transport modules it is **not** in the push-triggered CI jobs, because it pulls a container image. It belongs with the Docker-mode targets.

## Documentation runner (`test/e2e/docs`)

```bash
make test-e2e-docs      # ephemeral GitLab CE, then every page's marked blocks; Docker and Internet, never on CI
```

A page marks a shell block a reader runs with a fence option: `run` for a command that ends, held to a zero exit status, and `run=background` for one that keeps running, a server, left running while the page's later blocks run. Both go on a `bash` or `sh` fence and on its Spanish twin's, which `internal/testutil/docblocks` checks (`Page.RunBlocks`) as `site/scripts/check-i18n-code.mjs` does, and Expressive Code passes over them, so the rendered page does not change:

````markdown
```bash run=background
gitlab-mcp-server --http --http-addr=127.0.0.1:8080 --gitlab-url=https://gitlab.example.com
```
````

The target boots GitLab CE through the e2e orchestrator, `test/e2e/internal/dockerrun` (not a complete run: no skip gate, no Bitbucket fixture, no calls recorded), builds a reader image, and gives every page that marks a block a reader container of its own on the GitLab's Docker network: Debian with bash, curl, jq, sudo and openssl, the GitLab on the reader's own loopback at `127.0.0.1:8929` (socat, the reader's main process, forwards it there), the tree's binary on the `PATH` and, in the home directory, the release asset a reader downloads (not executable, and named `gitlab-mcp-server-linux-amd64`, the asset the pages' examples move, on any machine: it is the tree's binary, which `make e2e-docs-server-binary` builds for Linux on the architecture the Docker daemon reports, whatever the host runs, so an arm64 host checks the same steps). What a page takes as given is there too: a certificate and key for `mcp.example.com` at `/etc/ssl/mcp.crt` and `/etc/ssl/mcp.key`, `/run/gitlab-mcp` for a socket, and the stdio configuration: `~/.gitlab-mcp-server.env` holding `GITLAB_TOKEN` alone, the file Getting Started's token step writes (it reads the token from the terminal, so the runner cannot run it), and `/etc/gitlab-mcp/team.env` holding `GITLAB_URL` alone, the team file the stdio page names with `--env-file`, both at mode `0600`. Every start loads the home file, HTTP mode included, but only a stdio server reads `GITLAB_TOKEN`, and the team file is loaded only by a command that names it with `--env-file`, which no HTTP block does, so neither changes what an HTTP block runs. The blocks run in page order, each with `bash -e -o pipefail` from a file of its own, and the first that fails ends its page: a pipeline fails when any of its commands does, so a `curl` piped to `jq` fails its block when the request does, and a marked block pipes nothing into a command that exits before reading its input, such as `head`. Three substitutions are the only edits: `%%VERSION%%` becomes the `VERSION` file's release, as the site renders it; `https://gitlab.com` and `https://gitlab.example.com` become the GitLab as the reader reaches it, `http://127.0.0.1:8929`; `glpat-your-token` and `glpat-xxxx…` become the e2e user's token, which no report prints. Every `curl` a block runs fails on an HTTP answer of 400 or more, from the `fail-with-body` the runner writes into the reader's `~/.curlrc` before a page's first block: curl ends with status 0 on any answer it receives, so a block that prints a request, or only its status code, would otherwise pass on a renamed route, a refused token or a draining server, and a page that shows an error answer on purpose cannot mark that block. A background block runs until the page's next background block or the page's end, and must still be running at either; the first `run` block after it is its readiness probe, retried for up to a minute. The reader is named in the log with the `docker rm -f` that removes it if the run is interrupted.

`GITLAB_IMAGE` pins the release as it does for `make test-e2e-ce`. Running the package any other way (`go test -tags e2e ./test/e2e/docs/`) skips the live run and runs the negative controls: planted pages run in a local bash, where a command that fails, one that hangs, a server that exits on its flags or stops later, a server that never answers, and a `curl` answered 404, 401 or (as a readiness probe) 503 by a stand-in server must each fail with the page and the line, and nothing may be left running. CI's compile job runs them, with the check that every marked page reads with its twin.

What a page cannot run in a container (a client's registration command, a prompt that reads a token from the terminal, `systemctl`, `launchctl`, a `docker run` of the image) stays unmarked, and so does a block that only makes sense after a step the page describes in prose rather than prints. The pages' `--auth-mode=oauth` starts are marked, and run because the GitLab is reached on loopback: the server refuses a plain-HTTP instance anywhere else in OAuth mode, since the bearer tokens it forwards would cross a network in the clear, and the e2e GitLab serves plain HTTP on the Docker network. On the reader's loopback it is the GitLab on the same machine that a reader trying OAuth mode out would have, and every other block reaches the same instance there. An OAuth start is checked for accepting its flags and still running after the settle time, and for the metadata a page reads from it; no block sends it a bearer token, so none proves a token is verified against the GitLab, and an instance a start names besides the substituted one, such as `https://gitlab.internal.example.com`, passes only because a start contacts no instance.

The stdio path runs through `--check`, the first call a client would make, in the form the stdio page gives with the instance on the command line and with the team file. The bare `gitlab-mcp-server --check` of the stdio page, Getting Started and the command-line reference stays unmarked: with no `GITLAB_URL` it checks `https://gitlab.com`, the default, which the block does not print, so the runner cannot point it at the e2e GitLab, and the e2e token is not valid there. The collector half of the telemetry page (the `docker compose` blocks that bring `examples/telemetry` up, choose the identity policy and start the collector without the server) stays unmarked too: a reader has neither Docker nor a checkout of the repository. `make test-e2e-collector` holds that example to the server instead (`test/e2e/collector/example_test.go`, described under [Collector module](#collector-module)), without bringing it up, so the Compose start, the `curl` to its server and Grafana are what no run checks.

## Rebuilt suite (`test/e2e/gitlab`)

```bash
make test-e2e-ce        # ephemeral GitLab CE: the common and ce packages
make test-e2e-ee        # ephemeral GitLab EE with the cached license: the common, eebuild and ee packages
make test-e2e-ee-free   # ephemeral GitLab EE with no license: the common, ce and eebuild packages
make test-e2e-gitlab    # a self-hosted instance from .env; a package the instance cannot serve skips
make e2e-clean-orphans  # delete what runs started two hours ago or more left behind
```

The suite. Every test drives the **real `cmd/server` binary over stdio** through `test/e2e/internal/harness`, names its actions by canonical catalog ID, and runs each scenario on the dynamic, meta and individual surfaces as subtests. The runtime a test needs is decided by its package: `common` runs on every runtime (Free actions are verified on the CE catalog and on the licensed EE one, where schema pruning differs), `ce` holds the few facts that only hold without a license, `eebuild` holds what an Enterprise Edition build has with or without one and Community Edition has not (ADR-0028), and `ee` needs a Premium or Ultimate one. The build and the license are two things, so there are three instances to run on: Community Edition, Enterprise Edition nobody licensed, and Enterprise Edition with a license. `Env.Runtime()` says which build the run found (`Build`), and a scenario of `common` or `ce` whose answer the build decides asserts each build's own. A package pointed at the wrong runtime refuses before it writes anything, naming what it found and the target to run instead; `E2E_RUNTIME_MISMATCH=skip` turns that into skips.

Assert a refusal's wording through `assertMentions`, `mentionsAny`, `containsAny` or the `contains` of `harness.ExpectToolError` whenever the substring names a tool, an alias or an action ID: `make check-action-ids` (`cmd/audit_action_ids`) reads the substrings those helpers are handed and no other call, and holds each one to the catalog the way it holds the hint it quotes. A tool name, a registered alias or a dotted ID nothing resolves fails the push rather than the next licensed run, which is how issue 901 was found a month late; the excuses are the hint rule's own declaration tables, consulted without keeping any entry alive (a `gitlab_`-shaped token that is no tool, `hintToolExemptions`; a dotted token that is no ID, `proseExemptions`, and the `params.` class, `proseNonDomains`), plus one more: an alias a `Usage` line names by design, declared in `declaredAliasMentions`, which a test quoting that line quotes faithfully. A bare `strings.Contains` on served text is outside the gate: the suite uses it for needles that name nothing the catalog holds, a status code (`403`) or one of the server's fixed phrases (`unknown action`, `confirm=true`), and a quotation of a tool or an action written that way would go unread. Quote the canonical action ID the server writes, never a tool name, and assert each fact on its own rather than as one member of an either-or check whose other member always matches. A new assertion helper is read only once it is declared in `servedTextAssertions`, and a renamed one fails the gate until its entry follows it.

The read and preview sweeps, the resource and subscription sweeps and the prompt sweep bind what they call from one shared, read-only World (`fixture.SharedWorld`), built once per package and checked by a digest at the end of the run. Its core (a group, a project, a branch with a commit, a merge request, an issue, a label, a milestone) is what every read test stands on, so a core object the instance will not make fails the run. Beside it the World makes its extras best effort, each under its own bounded context: a tag and its release, an environment and a deployment into it, a feature flag, a deploy key, a project board, a project and a personal snippet, a wiki page, a group label and milestone, and a canceled pipeline with its one job, from a configuration whose workflow rule admits only API-created pipelines and whose job asks for a runner tag no runner carries, so an instance with a runner and one without end with the same pipeline. An extra the World cannot make (a pipeline that never reached a terminal state, a disabled wiki's 403) is left unbound with its reason. A name that means one object across the catalog (`pipeline_id`, `job_id`, `tag_name`, `environment_id`, `deployment_id`, `deploy_key_id`) is a plain binding, and the read, preview, resource and subscription sweeps log an unmade extra's reason beside every resource template naming it and every action requiring it. One that does not (`board_id`, a feature flag's `name`, `slug`, `snippet_id`, and the group templates' `label_id` and `milestone_iid`) is bound per resource template only, so the reason is logged beside that template alone: the disabled wiki's 403 appears beside the wiki template, and an action requiring a wiki's `slug`, a `board_id`, a feature flag's `name` or a `snippet_id` is not bound from the World at all and is logged as naming a parameter the World has no binding for. Outside the group templates, `label_id` and `milestone_iid` bind the project's label and milestone for every action, group actions included. Two more names are bound per template, beside the plain bindings: the release template's `tag_name` stands on the release rather than the tag, and the file template's `path` is the README the project was created with, which is always bound and so never logs a reason. The release domain's actions that address an existing release bind `tag_name` to the release as well, so an instance with the tag and no release logs the release's reason beside the release template and beside `release.get`, `release.link_list`, `release.update` and `release.delete` rather than reading or previewing them against a tag with no release. `release.link_get` and the release link mutations address the release the same way and also need a link id, the links, or a name and a URL, which the World never binds, so they are logged as naming a parameter the World has no binding for whatever became of the release. `release.create` keeps the tag, since its `tag_name` is the tag a new release will stand on, and so do the tag actions. One template is gated on an extra none of its variables names: the latest pipeline template reads whatever pipeline the project holds, so it is left unbound with the pipeline's reason only when GitLab created none, and stays bound when the World's pipeline was created and never settled. A subscription counts as accepted only once the server acknowledges it, and the subscription sweep subscribes and closes one template at a time on a session of its own, since the server holds at most ten watchers per credential. It fails on a decline its `knownDeclines` table does not name, since one past those is the watcher cap or a first read the World should have satisfied, and on a declared template the server acknowledges or no longer advertises, so an entry goes with the defect it names; a declared template the World could not bind on a run is logged as not judged there.

Coverage is what the server dispatched, in a test that passed, on a named runtime, surface and mode: every child runs with telemetry on and the harness reads its spans, and the calls are recorded under `dist/e2e-calls/<target>` for `cmd/audit_e2e_coverage`. A test's flush waits for the server's own span of every traced call the test made, whatever its method, for at most ten seconds and in practice about one export interval: a resource read, a prompt or a completion is spanned like a tool call and counts as arrived the moment its span lands, though only a span that names the tool or the action it ran is written as a dispatch line. A call made on a context that had already ended carries no trace, since neither transport sends it and no span of it can come. Each session line says whether the server's span of any of its calls arrived (`dispatch_observed`) and whether it made a traced call at all (`idle` when it made none; a subscribe on protocol 2026-07-28 carries no trace); the coverage command names an idle session apart instead of letting it hold its surface and mode unobserved, though a row whose sessions were all idle reads `dispatch_observed` false, with `idle_sessions` equal to `sessions`, since nothing about its telemetry was seen. Neither flag decides any credit, since a tool call is credited on the action its own span named. The shard lines carry schema version 2, which is when `dispatch_observed` came to count a span of any method and `idle` was added; a shard of version 1 is refused rather than folded, and a run recorded before it is re-recorded. The coverage command's `-baseline` alone still reads one, dropping its session lines, since it compares only what the calls credited and the old suite's baseline can never be recorded again. GitLab state is built through client-go by `test/e2e/internal/fixture`, never through the server under test, so fixture traffic is never coverage. Every file under `test/e2e/gitlab` and `test/e2e/internal` carries exactly `//go:build e2e` (doc.go carries none, and the harness's race seam pair carries `e2e && race` and `e2e && !race`), so one compile and one analysis run see the whole suite; the harness's own tests hold that, and hold the runtime packages to never assembling a server of their own and never taking an Env from `harness.NewDetached` or `harness.NewDetachedWith`, which skip the bootstrap and exist so the libraries' own tests can drive a whole builder against a stub GitLab (`NewDetachedWith` also tells the Env what the probe and the configuration would have said: an administrator's run, a setting, or the stand-in binary under `test/e2e/modeleval/testdata/standin` that the model evaluation's sessions run offline). The Docker lifecycle both targets share lives in the e2e orchestrator, `test/e2e/internal/dockerrun`, a Go program run with `go run -tags e2e`, and every run carries `-p 1 -count=1`: capability locks are process-local, and a cached PASS records no calls. `go run` reports any status the orchestrator ends with other than `0` as `1`, so the statuses this page names are the orchestrator's own, which reach the shell and CI as `1`. Nor does it pass on a signal sent to its own process: stop a run with Ctrl-C, which the terminal sends to the whole process group, or with SIGINT or SIGTERM sent to the orchestrator's process, and the teardown runs. The licensed run stays local; CI runs `common` and `ce` in the `e2e-gitlab` job of `e2e.yml`, which blocks and which `release.yml` reaches by calling that workflow.

### A complete run

`make test-e2e-ce`, `make test-e2e-ee` and `make test-e2e-ee-free` are the complete runs, the ones nothing may quietly leave out, and the record of what the suite covers is folded from the first two. The third stays out of the record because what only it drives, the `ce` package on an Enterprise Edition image and `eebuild` without a license, credits no action the other two leave uncovered; what it answers is whether an unlicensed Enterprise Edition instance behaves as the server says. The two runs of `de1ab3b49` ended with eleven skipped tests in seven test functions on CE and ten in five on EE, and nothing failed or even warned about any of them: the CE run passed, and the EE run failed for reasons that had nothing to do with its skips (issue 1014 listed five and three of those functions; the gate below found the rest). Six things make a run complete now, and a seventh stops any run, complete or not, against a GitLab the fine-grained action table has fallen behind, and a complete run against any GitLab but the release the table records.

- **The images are the ones their tags name today.** `docker compose up` pulls only a missing image, so a host kept testing the release it first pulled, five weeks old by then, and every scenario gated on a newer GitLab skipped. Before compose starts anything, the orchestrator asks the registry which image the GitLab and runner tags name, without pulling (`docker buildx imagetools inspect`, which answers Docker Hub anonymously), and compares that digest with the local image's `RepoDigests`. It pulls only when they differ, and then removes the image the pull replaced, by its ID, unless a tag still names it, a container was created from it, or Docker did not answer whether one does; it says which. A missing image is left to compose, and a reference pinned by digest asks nothing. When nothing says the local image is current (the registry cannot be reached or answers no digest, Docker cannot list the image's digests or the image carries none, or the pull fails), a complete run stops before the stack starts (issue 2144), with an `ERROR` line naming each such image, GitLab's and the runner's alike, and what could not be asked: it tests the image each tag names today, and a kept image may be a release weeks old. The refusal names the two ways out: pin the image by digest, which nothing asks the registry about, or by a tag with a registry Docker can reach, GitLab at the release the fine-grained action table records (`gitlab/gitlab-<runtime>:<release>-<runtime>.0`); or run with `E2E_GATE_SKIPS=false`, which is not a complete run. On a host whose Docker cannot reach the registry at all, a tag gets through only while its image is not yet local, since the next run asks about it again and stops, so the only complete run there pins both images by digest. An interrupt during the check stops any run before the stack starts and says it was interrupted, rather than reading the cancellation as a registry that could not be asked. Any other run keeps the local image with a warning and goes ahead. The question is bounded at sixty seconds, so a registry on a path that drops packets stops a complete run, or warns any other, rather than hanging it. The pull itself has no deadline, since the registry has just answered and a GitLab image is gigabytes a slow link can legitimately take a long time over. `GITLAB_IMAGE` still pins a release (a pinned tag is checked the same way) and `GITLAB_RUNNER_IMAGE` does the same for the runner. The run prints the release it tested, read from `/api/v4/version` rather than off the tag, before the tests and into the saved output. The decision lives in `test/e2e/internal/dockerrun/images.go`, whose tests drive it with a stand-in `docker` answering what the daemon and Docker Hub answered for the images the issue found stale. The other images the stack starts (the LDAP and Bitbucket fixtures, the nginx fixture service) are fixtures whose version decides nothing a scenario asserts, and are left to compose.
- **The scenarios that call a public URL run.** The GitHub, Gists and Bitbucket Cloud importers need `E2E_EXTERNAL_NETWORK=true`, which the harness keeps opt-in because such a test fails for reasons that have nothing to do with this server. A complete run turns it on unless the caller set it, since the host running one has Internet, and looks for the caller's value where the harness would have: the environment and the make command line, then the file `E2E_ENV_FILE` names, then the repository `.env`. A value written in `.env` is therefore honoured, which a default put into the process environment would have outranked. The credentials those scenarios also need are read from the repository `.env` as before.
- **Every fixture starts on both runtimes.** The Bitbucket Data Center fixture used to start under CE only, to keep a second JVM of about a gigabyte off the licensed run, and the Bitbucket Server import skipped on EE for it. The import is a Free action the `common` package drives on either runtime, so both targets start the fixture now.
- **A run that cannot be complete is refused before it starts.** With `E2E_GATE_SKIPS=true`, the orchestrator refuses to start when the caller turned `E2E_EXTERNAL_NETWORK` off or left the Bitbucket fixture out with `E2E_BITBUCKET=false`, naming which: either would skip scenarios nothing declares, and the gate would fail the run an hour later for a reason known before it began. It refuses `E2E_AUTH_THROTTLE_PROBE=true` too, looked for where the network switch is: the [throttle probe](#the-throttle-probe) it turns on changes an instance-wide setting, and a complete run turns the switch on for its final pass alone, so a switch a person set would have the main pass run the probe beside the other packages. It starts every complete run it does not refuse with that switch set to `false` in the environment. It reads the dotenv files with godotenv, the parser the harness reads them with, so a switch written in a spelling a shell would not take (`KEY: value`, `KEY = value`, a value after a reference to a variable nobody set) is seen and refused as the harness would read it, where the shell orchestrator, which sourced the file, missed it; and the environment outranks every file the harness reads. An offline host runs `make test-e2e-ce E2E_GATE_SKIPS=false`, which is not a complete run: its skips are held to nothing and its record says nothing about what the suite covers.
- **A skip nobody declared fails the run.** After the tests, the orchestrator hands the `go test -json` stream it just wrote to `cmd/audit_e2e_coverage -check-skips`, which fails on every skipped test that no entry of `cmd/audit_e2e_coverage/skip_declarations.go` covers for the run's runtime, and on every entry for that runtime no skip matched. An entry names the test, or a test whose every subtest it covers, a fragment its printed reason must contain, a category and a reason, so it excuses one skip for the reason it gives and for no other. The gate runs whatever the tests did and decides the status only of a run whose tests passed, so a failing run still prints its undeclared skips and is never reported as a skip finding. The targets turn it on with `E2E_GATE_SKIPS=true` unless the caller set it; the model evaluation targets share the orchestrator and do not. The table holds one entry, the [throttle probe](#the-throttle-probe), under `runs-last`: the main pass of every complete CE run skips it, and the run's final pass runs it alone, last, on the same stack. That entry excuses the main pass's skip only when the final pass's stream (`e2e-ce-final-log.json`, handed to the gate as `-final-results`) records the probe passed, so a final pass that failed it, skipped it or never ran fails the run, and any skip of the final pass itself fails it too. No skip of a scenario a complete run means to run in its main pass is declared. It held two more, the saved view lifecycle on each runtime, whose create GitLab answered with a 500 on 19.3.0 and 19.3.1-ee, until the teardown's copy of GitLab's exceptions log (`e2e-<runtime>-gitlab-exceptions.json`, taken before the volume holding it goes) named the exception on 19.4.1: the step that subscribes a user to a view locks the caller's user row while sign-in tracking has left unsaved changes on it, which every create and subscribe made with a token meets, and the create has already saved the view by then. Nothing a client sends avoids it, so the scenario asserts what it leaves: the view in the listing after a failed create, and nothing recorded after a failed subscribe.
- **The scenario that changes an instance-wide setting runs last, on the same stack.** The [throttle probe](#the-throttle-probe) turns GitLab's unauthenticated API throttle on for the whole instance, so it cannot run beside the other packages. A complete CE run skips it in the main pass and runs it alone in a final pass, after every other test and before the one teardown, with no second stack booted for it; the skip gate above holds that pass to having passed it.
- **A GitLab newer than the fine-grained table stops the run before the tests (issue 1155), and a complete run on any release but the table's (issue 2144).** The table the server judges a fine-grained grant by (`internal/tools/actiongrants/table_gen.go`) records one release (its `Version`), and the grant is judged only on that release's major.minor and on the prerelease of the release right after it; anywhere else every fine-grained session runs in phase A, and the scenarios that hold what a grant lists and may call would pass without checking either. So once the instance answers its version, the orchestrator asks `cmd/audit_e2e_coverage -check-release` (`test/e2e/internal/dockerrun/gates.go`) before `go test` starts, on every run and not only a complete one, and a release newer than both stops the run with exit `1` after the boot, the stack torn down as usual. The message names the release the instance runs and the one the table records, and the way back: `make gen-api-live` (it boots `gitlab/gitlab-ee:latest`; `go run ./cmd/gen_api_live/ -image <image>` boots another release) rewrites `docs/development/gitlab-api-live.json`, `make gen-action-grants` rewrites the table, `docs/development/action-requests.json` and the fine-grained permissions reference (`site/src/content/docs/reference/fine-grained-permissions.mdx` and its Spanish twin) and writes nothing while the derivation has a finding, which is where a release that changed an authorization shows up; commit both and start the run again. Meanwhile `GITLAB_IMAGE` pinned to the release the table records runs, and the message spells the two images (`gitlab/gitlab-ce:<release>-ce.0`, `gitlab/gitlab-ee:<release>-ee.0`). A release older than the table is that kind of pin rather than a stale table, so a run that is not complete runs it, in phase A, and the gate and the harness each say so in one line. A complete run does not (issue 2144): it asks the gate with `-complete`, which lets only the table's own release through, so an older release and the prerelease right after the table's stop it with exit `1` as well, the message naming the release found, the one the table records and the image that pins it. A complete run keeps `:latest` rather than pinning that tag itself, so the stop for a newer release still fires the day `latest` moves past the table. A version the instance did not answer, or answered in a shape that does not start with a major.minor as GitLab writes one (two numbers, neither with a leading zero), stops the run with exit `2` rather than passing it. The harness asks the same rule (`internal/testutil/e2erelease`) in its environment setup, so `make test-e2e` against a self-hosted instance stops with the same words before anything is prepared on it, as a fatal refusal that `E2E_RUNTIME_MISMATCH=skip` does not turn into skips: the harness bootstraps on the first test that asks it for the instance, that test fails with the refusal, every other one skips with a pointer to it, and the package exits `2`. The release workflow's E2E gate runs `e2e.yml` on `gitlab/gitlab-ce:latest`, so no release can be cut while the table is behind the GitLab a user installs; that is intended, and the remedy is the re-record above rather than pinning the gate's image. The model evaluation targets share the orchestrator and the harness and stop the same way.

A scenario that cannot run is therefore a decision someone wrote down, not a silence. Two that used to skip on CE assert instead: `TestTierPin_DetectionAgreesWithTheRuntimeProbe` holds the server to Free on a Community Edition image, which can hold no license, and `TestWorkItems_Lifecycle_IssueTypeCreateListGetUpdateDelete` pins the refusal client-go's work item documents cause there, since they select five licensed widgets Community Edition's schema does not define, so the day a client-go release with the fix is taken here, it fails and says to run the whole lifecycle on CE again.

Each step behind the list above has a test of its own beside it in `test/e2e/internal/dockerrun`, which drives the orchestrator with a stand-in for every command it runs: `images_test.go` for the image check, `settings_test.go` for what a complete run starts with or is refused for, `gates_test.go` for the skip and release gates and the coverage stamps, and `exceptions_test.go` for the copy of GitLab's exceptions log the teardown takes. `go test -tags e2e ./test/e2e/internal/dockerrun/` runs them without Docker or GitLab.

The CI job, `e2e-gitlab` in `e2e.yml`, is not a complete run and sets neither switch: it leaves the Bitbucket fixture out and holds none of the importers' credentials by design, and it keeps the `-check` floors. It pulls every image fresh, a hosted runner having none cached.

### The throttle probe

`TestAuthThrottle_InvalidTokens_SpendTheAddressUnauthenticatedAllowance` in the `ce` package is the evidence behind the reason the distinct-credential budget states (`internal/serverpool/distinct_token_budget.go`, issue 954): what a REST request carrying an invalid token costs the address it comes from. It turns GitLab's unauthenticated API throttle on with a limit of four requests in two minutes, sends invalid-token `GET /api/v4/user` requests itself, in `PRIVATE-TOKEN` as the server's legacy verification sends a token and once as a Bearer token as its OAuth verification does, has the real binary in legacy HTTP mode verify an invented token, reads what GitLab counted off the `RateLimit-*` headers it writes on every counted response, holds a server freshly started on each surface to serving a token GitLab accepts while the address is throttled, waits out the window to see whether a ban follows, and writes the instance's own throttle settings back, waiting the minute each GitLab process keeps them for on the way on and on the way off.

GitLab 19.5 counts that throttle with Labkit rather than Rack::Attack, which then safelists every request as `labkit_fully_enforced` (the `throttle_safelist` of each line in `api_json.log`). Labkit's window opens with the first request it counts and ends a period later, while the `RateLimit-Reset` and `Retry-After` GitLab writes describe a window aligned to the epoch. So the probe starts from a request counted as the first of its window, and waits for a window to end a full period after an answer counted in it, the answer that opened it for the window it spends, rather than by those headers, which name a moment up to a whole period away from the counter's.

The throttle is an instance-wide setting, so the probe never runs beside the other packages: a probe cut short before its cleanup would leave the throttle on for every package that runs after it. It runs only when `E2E_AUTH_THROTTLE_PROBE=true`, only in Docker mode, and on its own.

A complete CE run (`make test-e2e-ce`) runs it last, on the instance its main pass used. The main pass starts with the switch off, so the probe skips there, which `skip_declarations.go` declares under `runs-last`. Once the main pass is over, the orchestrator makes a final pass on the same stack: the probe alone (`finalPasses` in `test/e2e/internal/dockerrun/settings.go` names it), with the switch on in that pass's environment and nowhere else, into reports of its own (`e2e-ce-final-junit.xml`, `e2e-ce-final-log.json` and `e2e-ce-final-output.txt`). Then come the copy of GitLab's exceptions log and the one teardown, so nothing runs after the probe on the instance it changed and no second stack is booted for it. The final pass runs whatever the main pass ended with, since it is last and takes minutes and its verdict does not depend on the main pass's, unless GitLab no longer answers its readiness probe; a final pass that could not run leaves no stream, and the skip gate fails the run for the skip it then cannot excuse. The run's status is the main pass's when it failed, the final pass's when it did not, and the gate's when both passed. The final pass records no calls: the coverage record is joined with the main pass's stream, where the probe is the declared skip. A stack kept with `E2E_KEEP_STACK=true` after a final pass that was cut short can still have the throttle on.

To run it by hand, with the stack on another host as in [Running the fixture on another host](#running-the-fixture-on-another-host):

```bash
make e2e-server-binary
DOCKER_HOST=ssh://truenas E2E_DOCKER_GITLAB_URL=http://192.168.0.40:8929 \
E2E_AUTH_THROTTLE_PROBE=true E2E_BITBUCKET=false \
E2E_SERVER_BINARY=$PWD/dist/e2e/gitlab-mcp-server \
  go run -tags e2e ./test/e2e/internal/dockerrun ce -- -v -timeout 1800s -run '^TestAuthThrottle_' ./test/e2e/gitlab/ce/
```

It takes a few minutes after the boot, most of them spent waiting for settings and windows. Every request it sends is logged with the status, the throttle that counted it and the count, which is the record a change of the stated reason quotes; set `GITLAB_IMAGE` to the release the record should name.

### Go statement coverage of the binary

```bash
make test-e2e-ce COVER=1     # or test-e2e-ee, or test-e2e-gitlab
make test-e2e-stdio COVER=1  # or test-e2e-http, test-e2e-cloudflare-tunnel, or test-e2e-collector
make e2e-go-coverage         # merge, then the per-package table and the total
```

A second and different coverage question. `cmd/audit_e2e_coverage` says which **catalog actions** dispatched; this says which **statements of the program** ran: the startup path, the catalog build, the middleware chain, the error branches no live-GitLab scenario reaches. Nothing else in the tree asks it.

`COVER=1` builds the shared binary with `-cover` and gives every server child a `GOCOVERDIR` under `dist/e2e-cover/<target>`, through `E2E_COVER_DIR`. Every run target reads it: the three that drive the rebuilt suite against a GitLab, and `test-e2e-stdio`, `test-e2e-http`, `test-e2e-cloudflare-tunnel` and `test-e2e-collector`, which are the only thing in the tree that exercises the transport and so the only run that can measure it. Two names, the way the calls directory has two: `E2E_COVER_ROOT` is the make variable naming the parent `make e2e-go-coverage` searches, and `E2E_COVER_DIR` is the leaf one run is handed, exported to the harness, to the three transport modules and to the Docker orchestrator. The exported one must be absolute, like the calls directory and for the same reason (a child runs in a working directory of its own), and each target clears its own leaf first, the Docker orchestrator doing it for the two Docker targets since CI starts it without make.

What the variable means is the same in all four packages and how it is resolved is not, exactly as with `E2E_SERVER_BINARY`: the harness reads it through the run's settings and the three transport modules read the process environment alone. Each of them keeps its own reader (`test/e2e/{stdio,http,collector}/coverage_test.go`) because `test/e2e/internal/harness` is behind `//go:build e2e` and nothing compiled under another tag can import it, and a package all four could import would have to carry no build constraint at all, which is the one shape the gate over `test/e2e/internal` refuses. A copy that drifts is not silent: its target's leaf stays empty, and `make e2e-go-coverage` refuses an empty read rather than reporting zero percent.

A binary built with `-cover` writes one meta-data file when it starts and one counter file when it **exits normally**, which is why every harness here asks its children to stop and waits before it cancels their context: the cancel is a kill, a killed process runs no exit hook, and everything it executed is missing from the profile. The stdio module closes the client's end of stdin, the HTTP one sends the termination signal it already uses for its shutdown cases, and the collector one sends `os.Interrupt`, which also lets the server flush its last telemetry batch. The rebuilt suite's run ends with the count of counter files against the count of children started, which is where a child that died anyway is visible.

CI runs the gate instrumented, with no switch, which is the one place `-cover` is not opt-in. The blocking `e2e-gitlab` job is the only run of this suite that happens on every push, so a figure conditioned on anything would be a figure nobody ever sees; what it costs is a gate whose binary is not byte-identical to the one the release ships, and the instrumentation does nothing of its own, only counting statements and writing the tally at exit. A developer reproducing a CI failure with `make test-e2e-ce COVER=1` therefore drives the same binary CI did. The transport modules are the other way round: CI runs them as `go test -tags …`, which stages no binary and so builds no instrumented one, and their share of the figure comes from a local `make test-e2e-http COVER=1` and its siblings.

`make e2e-go-coverage` merges every directory holding coverage data, so a CE run and a licensed one fold into one figure, which is the honest one: a statement only the licensed catalog reaches was still reached. It writes `dist/e2e-reports/e2e-go-coverage.out`, prints the per-package table and the total, and fails rather than reporting zero when there is nothing to read, which is the shape of an uninstrumented build. Nothing is committed, no floor is applied, and the profile is never merged into `coverage.out`, which Sonar publishes as the unit suite's figure.

### Go statement coverage of the support packages

```bash
make test-e2e-ce             # or test-e2e-ee; no switch, the complete runs always write it
make e2e-support-coverage    # the offline half, merged with the runs, then the per-package table
```

The third question, about the suite's own code rather than the server's: how much of `test/e2e/internal/fixture` and `test/e2e/modeleval` the tests reach (issue 1461). The packages' offline tests reach most of it against a stub, the fixture builders, the model evaluation's worlds and the sessions that start the real binary included. What they leave is what only a GitLab reaches: the `harness.AtExit` hooks that run after a test binary's last test, the model evaluation's runs, which write no profile, and the builder branches a stub cannot stand in for. The offline figure is therefore read merged with the complete runs', never alone.

`make test-e2e-ce` and `make test-e2e-ee` hand the orchestrator the two packages as `E2E_COVERPKG` (the Makefile's `E2E_SUPPORT_COVERPKG`), and it builds every test binary of the run with `-coverpkg` naming them: the main pass writes `e2e-ce-coverprofile.out` (or `e2e-ee-`) beside its other reports, and the CE run's final pass `e2e-ce-final-coverprofile.out`. Both are removed before the run starts, whether or not it writes them, together with the stamps a complete run leaves beside them (`e2e-ce-coverprofile.complete`, below). What the runs test and their timeouts are unchanged; only the two packages are instrumented, in the test binaries, and nothing of the server, so it costs no build of its own and is not behind `COVER`. The suite's job in `e2e.yml` passes the same list to its CE run.

`make e2e-support-coverage` runs the two packages' offline tests on the same tree, with the model evaluation's switches emptied so a `.env` cannot make them a paid run, and the on-demand sweep's (`E2E_SWEEP_MIN_AGE`, `E2E_SWEEP_PREFIX`) emptied so one exported in the shell cannot make them delete anything, and hands both halves to `cmd/merge_coverage`: every `*-coverprofile.out` in the report directory as the run half, so a CE run, its final pass and a licensed run fold into one figure. A block two profiles carry counts once, and two profiles that disagree on a block, which is what profiles of two versions of a file look like, are refused, naming the file, rather than merged; the merge sees only the blocks, so the runs are to be of the tree being measured, which the record, below, checks for the two packages' sources. It prints one row per package (the offline figure, the runs', the merged one, and the statements only the runs reached), writes the merged profile to `dist/e2e-reports/e2e-support-coverage.out`, and appends the table to `E2E_SUPPORT_SUMMARY` when that names a file, which is how `e2e.yml` puts it on the run beside an artifact of its own, `e2e-support-coverage`. It refuses to run when no run left a profile.

No package the complete runs test imports `test/e2e/modeleval`, so `go test` warns that nothing being tested depends on it and the runs' column reads absent for it: its online code runs under `make modeleval-ce` and `make modeleval-ee`, which do not measure it.

A test binary writes its profile when its last test ends, inside `m.Run`, and `harness.Main` runs the `harness.AtExit` hooks after that: the World's teardown, the run's exit sweep and the model evaluation's record flush. What only those hooks reach is therefore not in a run's profile, though every complete run executes it.

```bash
make e2e-support-coverage-record    # after the complete runs the instance allows: writes docs/development/e2e-support-coverage.json
make check-e2e-support-coverage     # the gate the coverage job of CI runs, with no GitLab
```

The two packages are held to the whole-package rule against the merge, not against their offline figure ([Test Infrastructure](../../docs/development/test-infrastructure.md)). CI runs no GitLab, so the runs' half is committed: `make e2e-support-coverage-record`, run on the tree being committed after the complete runs the instance allows (`make test-e2e-ce`, and `make test-e2e-ee` with an EE license), writes the record, which keeps every declaration the runs reached into by its key and the hash of its text, and every package with the number of statements neither half reached. It takes a run profile only beside the stamp a complete run leaves: the orchestrator stamps the sources of the two packages before each pass of a complete run builds, the SHA-256 of every source file of them (the scenarios, the harness and the server that drive them are not stamped), and keeps the stamp as `<stem>-coverprofile.complete` only once the run ended with status 0, its main pass passed (and on CE its final pass, the one an EE run does not make) and every skip declared, so the record refuses the profile of a run that failed or skipped scenarios, and one whose stamp is not the tree's, which would credit what the run reached in the old code to the new code's hash. A record of the CE run alone leaves what only the licensed run reaches to neither half, inside the ceiling, until a licensed run is recorded. `make check-e2e-support-coverage`, which the coverage job of `ci.yml` runs, credits that reach to each declaration whose text is still what the runs ran and fails a package with more statements reached by neither half than the record allows. A change that rewrites or adds code only the runs reach therefore records a complete run of its tree, or reaches the code with a test, unless statements covered or deleted since the record leave as many to spare, since the ceiling is a count rather than a list. Below a stack's top that excess is a note only when the record predates the package, because a recorded declaration of it was dropped or its statement count moved, and the top records the run; an excess the record still describes, as an offline test lost leaves, or a rewrite outside every recorded declaration that keeps the count, fails on every layer. Until the first record is committed the gate reports the offline half and holds nothing.

## Quick Start

### Self-Hosted Mode

Requires a running GitLab instance with a Personal Access Token that has create/delete project permissions.

```bash
# Create .env in project root
cat > .env <<EOF
GITLAB_URL=https://gitlab.example.com
GITLAB_TOKEN=glpat-...
# Required when running webhook/custom-emoji tests outside Docker mode.
# Must be reachable from the GitLab instance, not just from the test process.
E2E_FIXTURE_URL=https://fixture.example.com
# Optional when GitLab must reach itself through a different URL for push mirror tests.
E2E_GITLAB_INTERNAL_URL=https://gitlab.example.com
EOF

# Run
make test-e2e-gitlab
```

With an administrator's token, each package turns off ten of the instance's request throttles and its two search limits before its first test, so a suite making thousands of calls is not answered 429, and puts back what the instance had when it ends, whether its tests passed or failed, and on a Ctrl-C or a termination signal. It reads the values first, and changes nothing on an instance that does not let it read them. A package that cannot put them back fails and prints the request that does. Three ends leave the limits off, because the test binary dies with no code of the harness running after it: a test that panics, a run that reaches its `-timeout` (a panic as well), and a kill. The values are in the log of every package, in the line that starts with `this run turns these limits off`: send its JSON with `PUT /api/v4/application/settings`. Do that before the next run, which takes what it finds for the instance's own, and for the same reason do not point two runs at one instance at a time. The Docker stack is thrown away after the run, so nothing is put back there (`disableRateLimiting` in `test/e2e/internal/harness/runtime.go`).

### Docker Mode

Uses an ephemeral GitLab CE container plus a Bitbucket Data Center import fixture. Requires Docker and the memory for them: the GitLab container runs four Puma workers (`puma['worker_processes']`), peaks at about 7.5 GiB in a complete CE run and 10 GiB in an EE one, and is capped at 12 GiB with no swap beyond it (`mem_limit` and `memswap_limit`), and the runner and the fixture services, Bitbucket among them, need memory beside it. Measured on 2026-10-04 against the GitLab 19.4.1 images, CE and EE.

What drives the run needs memory of its own, on the same host or another: the test binaries and the servers they start, dozens of them at once in `common`. Give the driver of the licensed run (`make test-e2e-ee`) 14 GiB. In a container capped at 10 GiB the kernel killed `common.test` while 51 servers held 9.2 GiB, and the complete run after it, capped at 14 GiB, peaked at about 10.5 GiB. Measured on 2026-12-30 against GitLab 19.7.0.

The host needs Docker with the compose and buildx plugins, Go (the version `go.mod` names) and [gotestsum](https://github.com/gotestyourself/gotestsum), which the targets install with `go install` when none is on the `PATH` (`ensure-gotestsum`), and nothing else: no python3, no curl, no jq. Everything a run does besides starting containers is Go, so a host that can build the repository can run the suite.

All Docker infrastructure is version-controlled in this directory:

- `docker-compose.yml`: GitLab CE or EE, the runner, Bitbucket, LDAP and the fixture service
- `internal/dockerrun/`: the orchestrator every Docker target runs with `go run -tags e2e ./test/e2e/internal/dockerrun ce|ee -- <go test arguments>`. It holds the GitLab and runner images to the images their tags name today, pulling only a newer one, and reads the release the run tested (`images.go`); brings the stack up and waits up to twenty minutes for GitLab, measured on the clock with the questions included (`readiness.go`); creates the test user and its token, installs the Enterprise license and writes `test/e2e/.env.docker` (`provision.go`, `license.go`, with the Rails runner snippets kept as Ruby in Go strings, `rails.go`); registers the CI runner (`runner.go`) and provisions the Bitbucket import fixture, appending `BITBUCKET_SERVER_*` (`bitbucket.go`); settles what a complete run is started with or refused for and names the scenario its final pass runs last (`settings.go`, see [A complete run](#a-complete-run)); hands a complete run's `go test -json` streams to the skip gate and asks the release gate, and stamps the sources each pass of a complete run measures, keeping the stamp only once the run ended complete (`gates.go`, see [Go statement coverage of the support packages](#go-statement-coverage-of-the-support-packages)); copies GitLab's exceptions log into the reports before the teardown deletes it (`exceptions.go`); and refuses to start over an earlier run's stamp, profile or final-pass report it cannot remove, since it would be read as this run's (`files.go`)
- `scripts/wait-for-gitlab.sh`: polls the readiness endpoint with curl, kept for the one workflow, `ee-schema.yml`, that boots GitLab without the orchestrator

All commands run from the **project root**. To keep the stack up after a run, for a look or to run one package again, set `E2E_KEEP_STACK=true`. The first command below is a provisioning pass: `-run '^$'` matches no test, so the orchestrator boots the stack, provisions it, writes `test/e2e/.env.docker` and leaves it up without running the suite, which a whole CE pass would take hours to do:

```bash
make e2e-server-binary
E2E_KEEP_STACK=true E2E_SERVER_BINARY=$PWD/dist/e2e/gitlab-mcp-server \
  go run -tags e2e ./test/e2e/internal/dockerrun ce -- \
  -run '^$' ./test/e2e/gitlab/ce/

set -a && source test/e2e/.env.docker && set +a
go test -v -tags e2e -p 1 -timeout 2700s ./test/e2e/gitlab/ce/

# Cleanup
docker compose -f test/e2e/docker-compose.yml --profile bitbucket down -v
```

The orchestrator generates the Bitbucket fixture's ephemeral admin password for each run, so a later `docker compose` command needs no password of its own to tear the stack down.

Or use the Makefile target:

```bash
make test-e2e-docker
```

### Running the fixture on another host

The containers need about 5 GB and a few cores for ten minutes of boot, which
is a poor fit for a busy workstation. Docker follows `DOCKER_HOST` (or the
active context), so the whole fixture can run elsewhere while the suite runs
here; the Makefile only has to know where GitLab is reachable from this
machine:

```bash
DOCKER_HOST=ssh://truenas \
E2E_DOCKER_GITLAB_URL=http://192.168.0.40:8929 \
make test-e2e-docker          # or test-e2e-ce, test-e2e-ee
```

`E2E_DOCKER_GITLAB_URL` is also handed to the container as its `external_url`,
so the `web_url` fields GitLab answers with name the address the tests reach.
The registry and Bitbucket follow the same host: the orchestrator
(`test/e2e/internal/dockerrun`) reads the host out of that URL whatever
port or path it carries, gives the registry `http://` that host on port 5050 as
its external URL, and looks for Bitbucket at `http://` that host on port 7990,
printing the address it derived. It publishes the Bitbucket port on the
loopback the Bitbucket URL (the derived one, or `E2E_DOCKER_BITBUCKET_URL` when
set) names: `127.0.0.1` for `localhost`, whatever its case, and the address
itself for a `127.x.y.z` address and for `[::1]`, since a port published on one
loopback address refuses a connection to another. A host name is resolved on
this machine, and one that resolves to loopback addresses alone (a Debian
hostname mapped to `127.0.1.1`, an `/etc/hosts` alias of `127.0.0.1`) is
published on that loopback, its first IPv4 one or `[::1]`. Any other URL is
published on `0.0.0.0`, since the orchestrator on this machine has to reach a
remote container's port: a name that also resolves to another address, one
that resolves to nothing here, and a name that only begins with `127.`, which
is never read as the address it is spelled like. A URL naming this machine by
its LAN address is published on `0.0.0.0` too, and
overriding `E2E_DOCKER_BITBUCKET_URL` moves the bind with it unless
`E2E_BITBUCKET_BIND` is set as well. The import test itself never dials
Bitbucket: GitLab does, over the compose network, at the address the
orchestrator recorded. `E2E_REGISTRY_EXTERNAL_URL`, `E2E_DOCKER_BITBUCKET_URL` and
`E2E_BITBUCKET_BIND` override each.
Before the derivation a remote run had to set both by hand, and one that did
not still passed: the import test skipped and the coverage record came out one
action short. The published ports are open on the remote host's network: use
it on a LAN you trust.

### Docker Enterprise Mode

Enterprise mode uses the same Docker topology with the EE image and a local
Ultimate subscription. Store a 24-character activation code in `.env` as
`ENTERPRISE_LICENSE` or `GITLAB_ACTIVATION_CODE`, or export it in the shell; the
orchestrator passes it to the GitLab EE container during startup.
`make test-e2e-ee` is the licensed run, and `make test-e2e-docker-enterprise`
is the same target under its older name. It runs the `common` and `ee`
packages of the rebuilt suite against the real binary: there is no Enterprise
build tag, and the package decides the runtime, so `ee` refuses an unlicensed
instance before it writes anything while `common` runs its Free actions on
the licensed catalog too. `make test-e2e-docker` is the CE run under its
older name.
After a successful activation-code run, the orchestrator exports the generated
license key to `test/e2e/.enterprise-license` with owner-only permissions. Future
runs prefer that ignored local cache and install it through the License API, so
they do not need to spend the activation code again. Delete the cache file to
force a fresh activation-code flow.
Legacy `.gitlab-license` keys can still be stored in `ENTERPRISE_LICENSE`; the
orchestrator installs those through the License API without writing the secret
into `test/e2e/.env.docker`.

```bash
make test-e2e-ee
```

The target runs the orchestrator with the `ee` runtime; to keep the licensed
stack up and run one package again, the first command below is a provisioning
pass that matches no test (`-run '^$'`), so it boots, licenses and provisions
the stack and leaves it up without running the suite. In Docker mode the
harness reads `test/e2e/.env.docker` itself, and builds `cmd/server` once per
process unless `E2E_SERVER_BINARY` names a build:

```bash
make e2e-server-binary
E2E_KEEP_STACK=true E2E_SERVER_BINARY=$PWD/dist/e2e/gitlab-mcp-server \
  go run -tags e2e ./test/e2e/internal/dockerrun ee -- \
  -run '^$' ./test/e2e/gitlab/ee/

E2E_MODE=docker go test -v -tags e2e -p 1 -count=1 -timeout 6600s ./test/e2e/gitlab/ee/

env GITLAB_IMAGE=gitlab/gitlab-ee:latest docker compose -f test/e2e/docker-compose.yml --profile bitbucket down -v
```

Docker mode enables pipeline and job tests that require a CI runner, and starts an internal fixture service used by webhook and custom emoji tests. The orchestrator also writes `E2E_FIXTURE_URL` and `E2E_GITLAB_INTERNAL_URL` into `.env.docker` so CI runs all non-EE tests without public Internet dependencies.

### What the orchestrator provisions on GitLab

Beyond the test user and PAT, the orchestrator prepares the instance so
coverage that used to skip can run:

- **Instance settings**: enables the `github`, `bitbucket`, and
  `bitbucket_server` importer sources (GitLab ships with them disabled) and
  sets `default_branch_protection=0` so unprotect-then-push flows cannot race
  GitLab's asynchronous default-branch protection job.
- **Container registry seed**: creates the `e2e-registry-seed` project and
  pushes `busybox:stable` with two tags (`seed-a`, `seed-b`) through the
  plain-HTTP registry at `localhost:5050`, recording `E2E_REGISTRY_PROJECT`
  in `.env.docker`. The push writes its auth into a scratch `DOCKER_CONFIG`
  instead of calling `docker login`, which needs an unlocked keychain on
  macOS. Without a docker CLI the registry tag tests skip.
- **Zoekt node seed** (EE only): writes one Zoekt node through
  `gitlab-rails runner` and records its ID as `E2E_ZOEKT_NODE_ID`, so the
  scenario that lists a node's namespaces has a node to name. No public API
  creates a node. The node was last seen in 2000, so GitLab counts it
  offline and never sends it work, and its URLs use the `.invalid` domain,
  which never resolves.
- **GitLab Pages** is enabled in the omnibus config; the Pages write test
  publishes a real deployment through a `pages` CI job before asserting.
- **Pending schema migration seed**: deletes the newest `schema_migrations`
  row via `gitlab-psql` and records its version as
  `E2E_DB_MIGRATION_VERSION`, so the mutating `db_migration_mark` path runs
  for real — the test's mark call re-inserts the row, leaving the instance
  as it started. The newest version is used because GitLab squashes old
  migrations and only recent versions still have a resolvable migration
  file.
- **Batched background migration seed**: writes one finished batched
  background migration through `gitlab-rails runner` and records its ID as
  `E2E_BATCHED_MIGRATION_ID`, so the read, pause and resume of a migration by
  its ID run. A fresh instance holds none and no API creates one; a finished
  one is never scheduled, and GitLab answers its pause and resume with the
  422 that names the state each needs, so every surface shares it unchanged.

### What the orchestrator provisions on Bitbucket

Both Docker targets also start a real Bitbucket Data Center container
(`e2e-bitbucket`, compose profile `bitbucket`) so `import_bitbucket_server`
runs instead of skipping, on CE and on EE alike:

- **Unattended setup** is driven by a `bitbucket.properties` file written
  before the stock entrypoint runs, using Atlassian's public 3-hour
  [timebomb Data Center test license](https://developer.atlassian.com/platform/marketplace/timebomb-licenses-for-testing-server-apps/)
  — long enough for an ephemeral run, torn down with the stack. Search is
  disabled and the embedded eval database is used, keeping the container at
  one ~1 GB JVM.
- **Fixture content**: project `E2E`, repository `fixture` with an initial
  commit seeded through the browse edit REST API, and an admin HTTP access
  token for the importer.
- The `BITBUCKET_SERVER_*` variables are appended to `.env.docker` with the
  compose-network URL (`http://e2e-bitbucket:7990`) because GitLab — not the
  test process — dereferences it. Provisioning is best-effort: on any
  failure it warns and the suite falls back to the documented skip.

### Optional operator credentials

Tests that talk to external services read the repository root `.env` (loaded
as a fallback in Docker mode; `.env.docker` values keep precedence) and skip
when unset:

| Variable                                                                                                                                    | Used by                                                                                                                                                                                                   |
| ------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GH_TOKEN`                                                                                                                                  | `import_github` / `import_cancel_github` / `import_gists` (a repository owned by the token's user is resolved via the GitHub API)                                                                         |
| `BITBUCKET_API_TOKEN`, `BITBUCKET_EMAIL`, `BITBUCKET_REPO_PATH`                                                                             | Bitbucket Cloud imports (Atlassian API token created **with Bitbucket scopes**, paired with the account email)                                                                                            |
| `BITBUCKET_SERVER_URL`, `BITBUCKET_SERVER_USERNAME`, `BITBUCKET_SERVER_TOKEN`, `BITBUCKET_SERVER_PROJECT_KEY`, `BITBUCKET_SERVER_REPO_SLUG` | `import_bitbucket_server` against a self-hosted Bitbucket Server (auto-provisioned by the Docker fixture; set manually only for self-hosted mode)                                                         |
| `E2E_DB_MIGRATION_VERSION`                                                                                                                  | The mutating `db_migration_mark` path (auto-seeded by the orchestrator in Docker mode; set manually only when debugging a genuinely stuck migration on a self-hosted instance; the error path always runs) |

Imported projects are registered for permanent deletion in the per-test
resource ledger.

### When to run a Docker run

Run one when a change touches tool registration, catalog projection or the
schemas a surface serves, or the pipeline, job, webhook, custom emoji or
mirror behaviour that only a runner and the fixture service exercise. A change
to a documentation page, or to a unit test against mocked GitLab responses,
does not need one. It is slower than the unit suite, and it is the check to
reach for in an architecture migration, because it drives the real GitLab API,
the MCP transport and every tool surface together.

### Reports, keeping the stack, and what to check

The orchestrator writes three files per run under `dist/e2e-reports/`
(`E2E_REPORT_DIR`), named after the runtime unless `E2E_REPORT_NAME` says
otherwise: `e2e-<runtime>-junit.xml`, the `go test -json` stream
`e2e-<runtime>-log.json` that the skip gate and `cmd/audit_e2e_coverage` read,
and the console output `e2e-<runtime>-output.txt`, beside the copy of GitLab's
exceptions log. A complete CE or `ee-free` run writes three more under the same stem with
`-final` added (`e2e-ce-final-junit.xml`, `e2e-ce-final-log.json` and
`e2e-ce-final-output.txt`), the reports of the final pass that runs the
[throttle probe](#the-throttle-probe) last. The stack is torn down with its volumes whatever the run
ended with; `E2E_KEEP_STACK=true` leaves it up, so GitLab's data and the
runner's logs can be read after a failure. Remove it afterwards with
`docker compose -f test/e2e/docker-compose.yml --profile bitbucket down -v`.

| Symptom                                             | What to check                                                                                                                    |
| --------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------- |
| GitLab never becomes ready                          | The memory and CPU Docker gives the containers (see [Docker Mode](#docker-mode))                                                 |
| The `ee` package refuses the instance as unlicensed | `ENTERPRISE_LICENSE` or the cached `test/e2e/.enterprise-license`; for a manual setup, the EE image and `GITLAB_ENTERPRISE=true` |
| Pipeline or job scenarios fail or skip              | The orchestrator's runner registration output and the values it left in `test/e2e/.env.docker`                                   |
| Webhook, custom emoji or mirror scenarios fail      | The health of the `e2e-fixture` container and the compose network URLs in `test/e2e/.env.docker`                                 |
| A rerun meets data from an earlier one              | The earlier stack was not removed with `down -v`: remove it and start again                                                      |

## Architecture

### Layout

| Path                        | What it holds                                                                                                                       |
| --------------------------- | ----------------------------------------------------------------------------------------------------------------------------------- |
| `test/e2e/gitlab/common`    | Scenarios any instance serves, run on CE, on EE without a license and on licensed EE alike                                          |
| `test/e2e/gitlab/ce`        | The few facts that hold only without a license                                                                                      |
| `test/e2e/gitlab/eebuild`   | What any Enterprise Edition build has and Community Edition has not, licensed or not                                                |
| `test/e2e/gitlab/ee`        | Premium and Ultimate scenarios                                                                                                      |
| `test/e2e/internal/harness` | The one route from a test to a server: the binary, the sessions, the verbs, the recorder, the per-test ledger and the waits         |
| `test/e2e/internal/fixture` | GitLab state built through client-go rather than the server under test, each builder registering its own undo, and the shared World |

A scenario names each action by its typed `harness.ActionID` and runs once per surface: `harness.SurfacesWith` builds the fixture once on the parent test and runs the body again on the dynamic, meta and individual surfaces as subtests, so the three are held to the same assertions.

The cases of a loop inside a surface run as named subtests too, through `Env.Run` rather than `e.T.Run`. A harness verb fails the test of the `Env` its session belongs to, so a case that called it on the surface's session under `e.T.Run` would end the surface's test from the case's goroutine, which the testing package refuses with a panic. `Env.Run` hands the case an `Env` bound to its own test, and `Session.In` hands it the surface's session reporting through that test: the same server, with the case's own context, ledger and record. The case shares its parent's place in the serial gate, which is counted per top-level test, and takes no lock of its own, since the parent holds every lock it declared until the case ends. A failed case ends that case alone, and the next one still runs:

```go
for _, action := range []harness.ActionID{actionGroupMemberOverrideSet, actionGroupMemberOverrideRemove} {
	e.Run(string(action), func(e *harness.Env) {
		refused := harness.ExpectToolError(s.In(e), action, params, "403")
		assertMentions(e, string(action)+" of a member no LDAP link synced", refused, "LDAP group link")
	})
}
```

`-run 'TestGroupMemberOverride_WithoutLDAP_IsRefused/meta/group.group_member_override_set'` then reruns one case on one surface.

### Sessions

A test asks its `Env` for a session by `harness.ServerConfig`: a tool surface, a protective mode (default, read-only or safe), a capability surface (full or minimal), a meta parameter-schema mode, and when it needs one a token, an exclusion list, an elicitation policy, a tier pin or the HTTP transport. Every field the server sees is a variable or a flag the released binary reads, and there is no way to hand the server a catalog of the test's own. Three fields configure the harness rather than the server: the elicitation policy, which is what the harness client advertises and does with a request, its `Responder`, which answers a scripted one, and `Private`, which is the session's lifetime. Sessions of one configuration are shared by the tests of a package, since nothing one test calls changes what the next is served; `Private: true` gives a test a server nobody else touches, stopped when the test ends.

The four guided flows (issue, merge request, release, project) are answered by a scripted client on every surface, in a private session per test and surface that ends with the test, with the auto-accept and no-elicitation policies beside them.

A session can run on a fine-grained personal access token (issue 952). `fixture.NewFineGrainedToken` mints one for a fixture user with exactly the scopes a test writes, through the route GitLab offers a token's own user, since the administrator route takes no grant; `fixture.StartupScopes` are the four permissions the server needs to learn what the token is (User, Namespace and Personal Access Token: Read for the user, Metadata: Read for the instance), and a scenario adds what it is about to them. The harness reads the token's grant and the instance's version the way the binary does, holds the session's listing to the decision the binary's middleware takes for it, and gives the session its reading (`Session.Authority`), so a scenario asserts the phase with `Session.FineGrainedPhase`, which answers what the grant decides (`harness.FineGrainedJudgement`): the listing and the calls (phase B) where the instance runs the release the action table was recorded from, the listing alone on the prerelease of the release right after it (what a nightly image and GitLab.com report), where every call phase A allows is handed to GitLab, and neither (phase A, naming the recorded release) on a release older than the table, which is how one scenario holds every state and skips none. Which release is which is `internal/testutil/e2erelease`, written apart from the server's own reading so the two are held to each other, and a release newer than both judged states never reaches a scenario: the run stops before any scenario reaches the instance until the table is re-recorded (see A complete run). A scenario that sends a fine-grained token's request GitLab is to refuse for a project the grant does not cover first waits, with `fixture.AwaitProjectAccess`, until the user sees that project: until the background job that refreshes the user's authorizations has run, GitLab answers 404 for it rather than the 403 naming the permission. A session on a group or project access token waits the same way before its first call, with `fixture.AwaitClientProjectAccess` and a client built on that token, which asks with the very credential the session runs on rather than with a classic token minted for a user. A refusal of a fine-grained session is classified under the server's own reason, `fine_grained`, and `harness.Withheld` accepts it on every surface. The session's lines record `credential: fine-grained`, which `cmd/audit_e2e_coverage` counts apart from every classic figure. `fixture.ProbeREST` and `fixture.ProbeGraphQL` ask GitLab directly what it answers a token, bypassing the server: the direct probes in `common/fine_grained_tokens_test.go` and `ee/fine_grained_graphql_test.go` hold each cause the table records to GitLab's own answer.

Resource subscriptions are driven through the real binary too. `TestSubscriptions_Sweep` subscribes to every subscribable template the World binds, one at a time on a session of its own, and counts one accepted only once the server acknowledges it; `TestSubscriptionDelivery_ChangedIssue_NotifiesTheSubscriber` changes an issue it owns and waits for the notification.

### Safety guardrails

- **Names**: `Env.Name` names every object a test creates after the run, the package and the test, so two runs and three packages can share an instance without one deleting another's fixtures.
- **Ledger**: every fixture builder registers the undo for what it created on the test's `Env`, and the ledger runs it when the test ends, under a bounded cleanup budget. Projects and groups are permanently removed.
- **Orphans**: a run sweeps what carries its own run ID at its exit, after every test's cleanup: every project and group the token owns, every personal snippet of the token's user (which no deletion of a project or a group takes along) and, with an administrator's token, every user. A run that was killed never reaches its exit, so what it left is swept by hand with `make e2e-clean-orphans`, against the instance `GITLAB_URL` names, read from the environment and then from `.env` by the test itself, so the target is one `go test` line any shell runs. That sweep knows no run ID: it reads the one each name carries and the second that run started, and deletes the same four kinds wherever the run started more than `E2E_SWEEP_MIN_AGE` ago, two hours by default. Each package stamps its own start, and its fixtures are in use no longer than its timeout plus the exit hooks' budgets: the timeout's alarm is a fatal panic, so the hooks run only after tests that ended in time, and then on the exit sweep's 5m and the World teardown's 3m. go test's own backstop only shortens that, with a SIGQUIT a tenth of the timeout past it (never less than a minute, 11m at 6600s) and a kill up to a tenth later. So a run started with the Makefile's default timeouts (6600s for each package, of a CE, self-hosted or licensed Docker run alike) is never touched while it goes; after a run started with a longer timeout, set `E2E_SWEEP_MIN_AGE` above that timeout plus 8m (on the make command line, in the environment or in `.env`, read in that order before the 2h default), and while a run started with `-timeout 0` is going, do not run the sweep at all. A self-hosted run going at the same time is not failed by it either: such a run fails at its end when a group or project it saw at its start is gone or renamed, and it leaves out of that check every object whose name carries a run identifier the harness minted (not one an `E2E_RUN_ID` override named), so an older run's leftover the sweep deletes does not count against it. The listings it cannot search for a shape are read whole, every user on the instance included with an administrator's token. A run started with `E2E_RUN_ID` carries no date in its names and is never reached that way: the harness sets a letter before any stamp such an override copies, so reusing the ID an earlier run logged cannot date a new run by the old one's start. `E2E_SWEEP_PREFIX=<prefix>` sweeps by name prefix instead, whatever run and however recent, and it cannot pick one run either. A name opens with the prefix its test or its builder chose (a test's own such as `adm-alert-` or `member-`, a builder's such as `snippet-` and `mergetrain-`, `proj-` and `grp-` when a test names none, and the World's `e2e-world-` and `world-snippet-`), never with the run ID, so a prefix picks what some tests named across every run; reaching an `E2E_RUN_ID` run that way takes one sweep per prefix its tests used, and each also reaches other runs, live ones included. The one prefix applies to all four kinds at once, and an object of the token user's own whose name opens with it is deleted too, as one whose name carries an old run ID is by the default. The prefix is read from the make command line or the environment only, never from `.env`, on purpose: one left there would turn every later clean into a sweep by name that reaches live runs. The test the target runs skips when neither variable is set, which guards only a bare `go test` of it, since the target hands it the two-hour default.
- **Push pipelines**: a commit of a pipeline configuration carries `fixture.SkipCIMarker` in its message, so its push runs nothing on the one runner beside the pipeline the scenario creates, which still runs: GitLab ignores the marker for a pipeline created through the pipelines API, a trigger token or a bridge, and records only a skipped pipeline, with no job, for the push. A commit the marker would harm goes without it and says why in a `//gitlab:allow-push-pipeline <reason>` line directly above it: the release job, whose tag pipeline runs on the same commit; the merge request helper, since GitLab's merge request pipeline service honors the marker and the auto-merge scenario arms the merge against the push's own pipeline, which the marker would record skipped; and the configurations whose workflow rules already refuse a push pipeline, where GitLab judges the marker first and would record a skipped pipeline that is not there today. `TestCICommits_EveryOne_SkipsThePushPipelineOrSaysWhy` in the fixture package fails on a commit with neither. It reads every commit of `.gitlab-ci.yml` under `test/e2e` made through `fixture.CommitFile`, client-go's commit options or the repository files API with the path spelled out, as `fixture.CIFilePath` or the literal, and the message as it is written where the commit is made. A commit made through a tool call, or with the path in a variable, is beyond it, and so is a message it would have to follow to a constant: the World's is one, and `TestCreateWorldPipeline_Cancelled_BindsPipelineAndJob` holds that commit to carrying no marker.
- **Shared state**: a test that changes something every other test can observe declares a `harness.Lock` (instance-global settings, the current user's own state, the CI runner, the license), and the holders of one lock run one after another; `harness.Serial` is for a change nothing else can run beside, such as installing or removing the license.
- **Requirements**: `harness.Needs` declares what the instance must provide (an administrator, a runner, the fixture service, an external network, a licensed tier, or with `harness.GitLabAtLeast` the GitLab release that first mounts a route the test calls), and a test whose needs the run does not meet is skipped before it touches GitLab. On a complete Docker run such a skip fails the run unless it is declared ([A complete run](#a-complete-run)), so a need is a statement about a partial run, such as a self-hosted instance without a runner, and never a way to leave a scenario out of a complete one.

## Running Individual Workflows

A surface is a subtest of every scenario rather than a test family of its own, so `-run` names the subtest:

```bash
# One scenario, on all three surfaces
go test -v -tags e2e -p 1 -timeout 600s -run TestIssue_Lifecycle ./test/e2e/gitlab/common/

# One scenario on the dynamic surface alone
go test -v -tags e2e -p 1 -timeout 600s -run 'TestIssue_Lifecycle/dynamic' ./test/e2e/gitlab/common/

# Every scenario, dynamic surface only
go test -v -tags e2e -p 1 -timeout 2700s -run '/dynamic$' ./test/e2e/gitlab/common/
```

## Compile-Only Check

Verify E2E code compiles without needing a GitLab instance:

```bash
go test -tags e2e -c -o /dev/null ./test/e2e/gitlab/...  # Linux/macOS
go test -tags e2e -c -o NUL ./test/e2e/gitlab/...         # Windows
```

## Domain Coverage

**Core lifecycle**: user → project CRUD → commits → branches → tags → releases → issues → labels → milestones → members → upload → MR lifecycle → notes → discussions → search → groups → pipelines → packages → cleanup

**Extended domains (meta-tool workflow)**: wikis, CI variables, CI lint, environments, issue links, deploy keys, snippets, issue discussions, draft notes, pipeline schedules, badges, access tokens, award emoji

**Dynamic surface workflow**: public tool inventory, find, execute, standalone project discovery, multi-intent discovery, and destructive-action confirmation guard

**Docker-only domains**: pipeline create/get/cancel/retry/delete, job get/log/retry/cancel

**MCP capability tests**: elicitation, the four guided flows (issue, merge request, release, project) on every surface, each answered by a scripted client in a private session per test and surface, with the auto-accept and no-elicitation policies beside them
