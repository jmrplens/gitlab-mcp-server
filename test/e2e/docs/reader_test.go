// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// reader_test.go is the reader of the live run: a disposable container on the
// e2e GitLab's Docker network, built from readerDockerfile, holding the
// tree's server binary and what the pages take as given.
//
// Everything goes through the docker command, as the rest of test/e2e does,
// and nothing is bind-mounted: the binary is copied in, and a block's text is
// written through docker exec, so the daemon can be on another machine
// (DOCKER_HOST), as the Docker orchestrator allows.
package docse2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os/exec"
	"strings"
)

// readerImage is the tag the reader is built under. The build caches its
// layers, so a run after the first rebuilds nothing.
const readerImage = "gitlab-mcp-docs-reader:local"

// readerHome is the reader's home directory and the directory every block
// runs in.
const readerHome = "/root"

// readerAsset is the name the reader's downloaded copy of the binary takes in
// its home directory: the Linux x86_64 release asset, the one the pages'
// examples move into place. It keeps that name whatever the machine's
// architecture, since the file is the tree's binary built for Linux on the
// architecture the Docker daemon reports (make e2e-docs-server-binary), so a
// run on an arm64 host checks the same steps instead of failing on a name the
// pages do not print.
const readerAsset = "gitlab-mcp-server-linux-amd64"

// readerGitLabPort is the port on the reader's loopback where the e2e GitLab
// answers, through the forwarder the reader runs as its main process. A
// server started with --auth-mode=oauth refuses a plain-HTTP instance off
// loopback, since a bearer token would cross the network in the clear, and
// the e2e GitLab serves plain HTTP on the Docker network; on the reader's own
// loopback it is an instance that start accepts, as a reader's local GitLab
// would be. No page names this port, so no block's server can take it.
const readerGitLabPort = "8929"

// readerTokenFile is the dotenv file Getting Started's token step writes in
// the home directory, GITLAB_TOKEN and nothing else, which the stdio pages
// take as written. The runner cannot run that step, since it reads the token
// from the terminal, so the reader is given the file it leaves behind. Only a
// stdio server reads GITLAB_TOKEN, so the file changes nothing an HTTP block
// does.
const readerTokenFile = readerHome + "/.gitlab-mcp-server.env"

// readerTeamFile is the dotenv file the stdio page names with --env-file: a
// team's file holding the instance its members share, GITLAB_URL and nothing
// else, so the token still comes from each member's own file. Only a command
// that names it reads it, so no other page sees it.
const readerTeamFile = "/etc/gitlab-mcp/team.env"

// readerDockerfile builds the reader: a Debian with the tools the pages'
// shell blocks call, socat for the loopback forwarder, and what the pages
// take as a prerequisite rather than print as a step, a certificate and key
// for mcp.example.com where the TLS examples read them and the directory the
// socket examples listen in. It is piped to docker build rather than kept as
// a file, so it needs no build context and is not a Dockerfile of the
// repository's.
const readerDockerfile = `FROM debian:trixie-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends bash ca-certificates curl jq openssl procps socat sudo \
 && rm -rf /var/lib/apt/lists/*
RUN openssl req -x509 -newkey rsa:2048 -nodes -days 30 \
      -subj /CN=mcp.example.com \
      -addext subjectAltName=DNS:mcp.example.com,DNS:localhost,IP:127.0.0.1 \
      -keyout /etc/ssl/mcp.key -out /etc/ssl/mcp.crt \
 && mkdir -p /run/gitlab-mcp
WORKDIR /root
`

// docker runs the docker command with args and returns what it printed to
// standard output; a failure carries what it printed to standard error.
func docker(ctx context.Context, bin string, stdin []byte, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("docker %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// buildReader builds the reader image and returns its tag.
func buildReader(ctx context.Context, bin string) (string, error) {
	if _, err := docker(ctx, bin, []byte(readerDockerfile), "build", "--quiet", "--tag", readerImage, "-"); err != nil {
		return "", err
	}
	return readerImage, nil
}

// gitlabNetwork returns the Docker network the e2e GitLab of compose file
// runs on, the one its gitlab service's container joined first.
func gitlabNetwork(ctx context.Context, bin, compose string) (string, error) {
	id, err := docker(ctx, bin, nil, "compose", "-f", compose, "ps", "-q", "gitlab")
	if err != nil {
		return "", err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return "", errors.New("the e2e GitLab is not running: docker compose lists no container for its gitlab service")
	}
	out, err := docker(ctx, bin, nil, "inspect", "--format", "{{range $name, $_ := .NetworkSettings.Networks}}{{println $name}}{{end}}", id)
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(out) {
		if name := strings.TrimSpace(line); name != "" {
			return name, nil
		}
	}
	return "", fmt.Errorf("the e2e GitLab's container %s is on no network", id)
}

// loopbackGitLab returns, for the e2e GitLab's URL on the Docker network, the
// address the reader's forwarder connects to and the URL the GitLab has on
// the reader's loopback, the one the pages' instances become. Only a
// plain-HTTP URL is forwarded: the loopback URL is plain HTTP, and an https
// GitLab answering behind it would be spoken to in the wrong protocol.
func loopbackGitLab(internal string) (target, loopback string, err error) {
	u, err := url.Parse(internal)
	if err != nil {
		return "", "", fmt.Errorf("the e2e GitLab's URL %q: %w", internal, err)
	}
	if u.Scheme != "http" || u.Hostname() == "" {
		return "", "", fmt.Errorf("the e2e GitLab's URL %q is not a plain-HTTP URL with a host, which is what the reader forwards to its loopback", internal)
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	loopback = "http://" + net.JoinHostPort("127.0.0.1", readerGitLabPort) + strings.TrimSuffix(u.EscapedPath(), "/")
	return net.JoinHostPort(u.Hostname(), port), loopback, nil
}

// reader is a running reader container, the shell of the live run.
type reader struct {
	bin  string
	name string
}

// readerForwarderReady waits for the forwarder to listen on the reader's
// loopback, so the first block never finds the GitLab missing because the
// container had only just started.
const readerForwarderReady = `for _ in $(seq 1 50); do (exec 3<>/dev/tcp/127.0.0.1/` + readerGitLabPort + `) 2>/dev/null && exit 0; sleep 0.1; done
echo "nothing listens on 127.0.0.1:` + readerGitLabPort + `, where the reader forwards the e2e GitLab" >&2; exit 1`

// startReader starts a reader named name from image on network, whose main
// process forwards its loopback port readerGitLabPort to gitlab, the address
// loopbackGitLab returns, and copies the server binary in twice: onto the
// PATH, as an install leaves it, and into the home directory as asset, the
// file a reader downloads from a release, without the executable bit a
// download does not carry.
func startReader(ctx context.Context, bin, image, network, name, gitlab, binary, asset string) (*reader, error) {
	forward := []string{"socat", "TCP-LISTEN:" + readerGitLabPort + ",bind=127.0.0.1,fork,reuseaddr", "TCP:" + gitlab}
	run := append([]string{"run", "--detach", "--init", "--name", name, "--network", network, "--workdir", readerHome, image}, forward...)
	if _, err := docker(ctx, bin, nil, run...); err != nil {
		return nil, err
	}
	r := &reader{bin: bin, name: name}
	steps := [][]string{
		{"exec", name, "bash", "-c", readerForwarderReady},
		{"cp", binary, name + ":/usr/local/bin/gitlab-mcp-server"},
		{"cp", binary, name + ":" + readerHome + "/" + asset},
		{"exec", name, "chmod", "0644", readerHome + "/" + asset},
	}
	for _, step := range steps {
		if _, err := docker(ctx, bin, nil, step...); err != nil {
			return r, err
		}
	}
	return r, nil
}

// configure gives the reader the stdio configuration the pages take as
// written: readerTokenFile holding token and readerTeamFile holding
// gitlabURL, the GitLab as the reader reaches it, each at mode 0600. The
// token reaches its file on docker exec's standard input, never on a command
// line.
func (r *reader) configure(ctx context.Context, gitlabURL, token string) error {
	files := []struct{ path, content string }{
		{readerTokenFile, "GITLAB_TOKEN=" + token + "\n"},
		{readerTeamFile, "GITLAB_URL=" + gitlabURL + "\n"},
	}
	for _, f := range files {
		if err := r.write(ctx, f.path, []byte(f.content)); err != nil {
			return fmt.Errorf("writing %s: %w", f.path, err)
		}
		if _, err := docker(ctx, r.bin, nil, "exec", r.name, "chmod", "0600", f.path); err != nil {
			return err
		}
	}
	return nil
}

// write puts content at name, under the reader's home when name is relative,
// through docker exec.
func (r *reader) write(ctx context.Context, name string, content []byte) error {
	_, err := docker(ctx, r.bin, content, "exec", "--interactive", "--workdir", readerHome, r.name,
		"bash", "-c", `mkdir -p "$(dirname "$1")" && cat >"$1"`, "bash", name)
	return err
}

// run runs script with bash in the reader's home and returns its standard
// output and standard error together. The error of a script that ran and
// failed is the docker command's, whose exit status is the script's.
func (r *reader) run(ctx context.Context, script string) (string, error) {
	//#nosec G204 -- the script is the runner's own, run in the disposable reader the test started
	cmd := exec.CommandContext(ctx, r.bin, "exec", "--workdir", readerHome, r.name, "bash", "-c", script)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// remove removes the reader and everything it ran.
func (r *reader) remove(ctx context.Context) error {
	_, err := docker(ctx, r.bin, nil, "rm", "--force", r.name)
	return err
}
