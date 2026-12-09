// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package docse2e runs the shell blocks the documentation marks as runnable,
// as a reader would type them, against the GitLab the end-to-end suite boots
// in Docker, so a command that stops working fails a check instead of a
// reader (issue 1111).
//
// A page marks a block with a fence option that
// internal/testutil/docblocks reads: `run` for a command that ends, held to
// a zero exit status, and `run=background` for one that keeps running, a
// server, started and left running while the page's later blocks run:
//
//	```bash run=background
//	gitlab-mcp-server --http --http-addr=127.0.0.1:8080 --gitlab-url=https://gitlab.example.com
//	```
//
// The Spanish twin marks the same blocks, which docblocks checks, so a reader
// of either language follows the steps the runner took.
//
// Each page runs in a reader of its own: a disposable container on the e2e
// GitLab's network, with bash, curl, jq, sudo and openssl, the e2e GitLab on
// its own loopback at 127.0.0.1:8929, forwarded there by socat as the
// reader's main process, the tree's server binary on its PATH and, in the
// home directory, the release asset a reader
// downloads (not executable, as a download is not), named
// gitlab-mcp-server-linux-amd64 as the pages' examples name it whatever the
// machine's architecture, since it is the same binary: the tree's, built by
// make e2e-docs-server-binary for Linux on the architecture the Docker daemon
// reports, whatever the host runs. It also holds what a page
// names as a prerequisite rather than a step: a certificate and key for
// mcp.example.com at /etc/ssl/mcp.crt and /etc/ssl/mcp.key, the directory
// /run/gitlab-mcp for a socket, and the stdio configuration the pages take as
// written: ~/.gitlab-mcp-server.env holding GITLAB_TOKEN alone, the file
// Getting Started's token step writes (it reads the token from the terminal,
// so the runner cannot run it), and /etc/gitlab-mcp/team.env holding
// GITLAB_URL alone, the team file the stdio page names with --env-file. Every
// start loads the home file, HTTP mode included, but only a stdio server reads
// GITLAB_TOKEN, and the team file is loaded only by a command that names it
// with --env-file, which no HTTP block does, so neither changes what an HTTP
// block runs.
//
// The marked blocks of a page run in page order in that reader, each from its
// own file with `bash -e -o pipefail`, so a failing command ends its block as
// it would end a script, and a pipeline fails when any of its commands does:
// a curl piped to jq fails its block when the request does, where a reader's
// terminal would show only jq's empty answer. A marked block therefore pipes
// nothing into a command that exits before reading its input, such as head,
// which would fail the command writing to it.
//
// A block is run as the page prints it, with three substitutions and no
// other edit: %%VERSION%% becomes the release the tree's VERSION file names,
// as the site renders it; https://gitlab.com and https://gitlab.example.com,
// the instances the pages name, become the e2e GitLab as the reader reaches it,
// http://127.0.0.1:8929; and the token placeholders glpat-your-token and
// glpat-xxxx… become the e2e user's token, which no failure report prints.
// The GitLab is reached on loopback rather than at its address on the Docker
// network because a server started with --auth-mode=oauth refuses a
// plain-HTTP instance anywhere else, since the bearer tokens it forwards would
// cross a network in the clear, and the e2e GitLab serves plain HTTP. On
// loopback the pages' OAuth starts are accepted, and every other block
// reaches the same GitLab. What an OAuth start is checked for is that it
// accepts its flags and is still running after the settle time, and its
// metadata where a page reads it: no block sends it a bearer token, so none
// proves a token is verified against the GitLab.
//
// Every curl a block runs fails on an HTTP answer of 400 or more: before a
// page's first block the runner writes fail-with-body into the reader's
// ~/.curlrc. curl ends with status 0 on any answer it receives, so without it
// a block that prints a request, or only its status code, would pass on a
// renamed route, a refused token or a draining server, and a readiness probe
// would take a 503 for a server that is up. A page that shows an error answer
// on purpose cannot mark that block.
//
// A background block keeps running until the page's next background block
// starts or the page ends, and either must find it still running: a server
// that exits on a flag it refuses fails its block. The first `run` block after
// a background one doubles as its readiness probe and is retried until it
// passes or the readiness window closes; every later block runs once. The
// first failing block ends its page, since the steps after it build on it.
//
// The tests carry the e2e build tag. The live run needs the Docker GitLab and
// runs only from make test-e2e-docs, never on CI; the negative controls,
// which hold the runner to failing on a block that fails, hangs, or a server
// that stops, need neither GitLab nor Docker and run with any go test of the
// package.
package docse2e
