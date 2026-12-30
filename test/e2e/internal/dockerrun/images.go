// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// images.go answers which image a Docker run tests, and whether it is the one
// its tag names today.
//
// The reason it exists is that `docker compose up` pulls an image only when
// it is missing. A host kept testing the GitLab release it first pulled, five
// weeks old by the time anyone looked, and every scenario gated on a newer
// release skipped while the run stayed green. Pulling on every run would fix
// that at the cost of gigabytes a run for nothing, so a run asks the registry
// which image the tag names now, without pulling, and pulls only when that is
// not the image it holds. A complete run (E2E_GATE_SKIPS=true) stops before
// the stack starts when the registry could not say, since it tests the image
// each tag names today and a kept image may be weeks old (issue 2144); any
// other run warns and goes ahead.

package main

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/joho/godotenv"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actiongrants"
)

// The ways a local image can stand against the registry.
const (
	// freshCurrent is a local image that is the one the tag names now.
	freshCurrent = "current"
	// freshStale is a local image the tag no longer names, so the registry
	// has a newer one.
	freshStale = "stale"
	// freshUnrecorded is a local image that carries no registry digest at
	// all, since it was built or loaded here, so there is nothing to compare.
	freshUnrecorded = "unrecorded"
)

// imageFreshness says how a local image stands against the registry, given
// the digest the registry's tag names now and the local image's RepoDigests,
// one per line. A digest is the image's content address, so a match under
// any repository name is the same image: a pull through a mirror records the
// digest the registry does.
func imageFreshness(digest, repoDigests string) string {
	recorded := false
	for line := range strings.SplitSeq(repoDigests, "\n") {
		if line == "" {
			continue
		}
		recorded = true
		if line[strings.LastIndex(line, "@")+1:] == digest {
			return freshCurrent
		}
	}
	if recorded {
		return freshStale
	}
	return freshUnrecorded
}

// registryTimeout bounds the question registryDigest asks. A registry that
// refuses the connection, or whose name does not resolve, answers at once;
// one on a path that drops packets would hold the run until TCP gave up,
// instead of letting it keep the local image with a warning, or stop a
// complete run, which tests no image the registry has not confirmed.
const registryTimeout = 60 * time.Second

// digestPattern is what a registry digest looks like.
var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// registryDigest returns the digest the registry's tag names now, without
// pulling anything: `docker buildx imagetools inspect` reads the manifest from
// the registry and answers Docker Hub anonymously. It reports false when the
// registry could not be asked, did not answer within registryTimeout, or
// answered something that is not a digest.
//
// The template prints the field instead of naming it alone: buildx 0.25
// answers any template that opens with the manifest with its whole description
// of the image.
func (o *orchestrator) registryDigest(ctx context.Context, reference string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, registryTimeout)
	defer cancel()
	out, status, err := o.output(ctx, command{name: "docker", args: []string{
		"buildx", "imagetools", "inspect", "--format", "{{print .Manifest.Digest}}", reference,
	}})
	if err != nil || status != 0 {
		return "", false
	}
	digest := strings.TrimSpace(out)
	if !digestPattern.MatchString(digest) {
		return "", false
	}
	return digest, true
}

// inspect asks the daemon for one field of an image and reports whether it
// answered.
func (o *orchestrator) inspect(ctx context.Context, format, reference string) (string, bool) {
	out, status, err := o.output(ctx, command{name: "docker", args: []string{"image", "inspect", "--format", format, reference}})
	if err != nil || status != 0 {
		return "", false
	}
	return out, true
}

// refreshImage brings one local image up to the one its tag names now, pulls
// only when that is another image, and reports whether the image compose will
// start is known to be the one its tag names today:
//
//   - no local image: nothing is done, and compose pulls it as it always has,
//     which is the current one;
//   - a reference pinned by digest: nothing is done, since a digest never
//     moves and compose pulls it when it is missing;
//   - the local image is the current one: nothing is done;
//   - the registry has another: it is pulled, and the image it replaced is
//     removed when no tag and no container still holds it, which decides
//     nothing about the image the tag now names.
//
// Anything else leaves the local image unconfirmed: a registry it cannot
// reach or that does not answer in time, a daemon that cannot list the image's
// digests, an image that carries none, a pull that fails, and an interrupt
// before docker answered. A run that is not complete keeps the image and says
// so as a warning. A complete run (complete) says it as an error with nothing
// kept, since it tests the image its tag names today and the caller stops it
// before the stack starts (issue 2144).
func (o *orchestrator) refreshImage(ctx context.Context, reference string, complete bool) bool {
	if strings.Contains(reference, "@sha256:") {
		fmt.Fprintf(o.stdout, "    %s: pinned by digest, which never moves; nothing to ask the registry\n", reference)
		return true
	}
	localID, ok := o.inspect(ctx, "{{.Id}}", reference)
	if !ok && ctx.Err() != nil {
		return o.interruptedImage(ctx, complete, reference, "docker could say whether there is a local image")
	}
	if !ok {
		fmt.Fprintf(o.stdout, "    %s: no local image; compose pulls it\n", reference)
		return true
	}
	localID = strings.TrimSpace(localID)
	repoDigests, ok := o.inspect(ctx, "{{range .RepoDigests}}{{println .}}{{end}}", reference)
	if !ok && ctx.Err() != nil {
		return o.interruptedImage(ctx, complete, reference, "docker could say which registry digests the local image "+localID+" carries")
	}
	if !ok {
		return o.unconfirmedImage(complete, reference,
			"docker could not say which registry digests the local image "+localID+" carries, so nothing says whether it is current", "keeping it")
	}
	digest, ok := o.registryDigest(ctx, reference)
	if !ok && ctx.Err() != nil {
		return o.interruptedImage(ctx, complete, reference, "the registry could say which image its tag names now")
	}
	if !ok {
		return o.unconfirmedImage(complete, reference,
			"docker buildx imagetools inspect could not ask the registry which image its tag names now", "keeping the local image "+localID)
	}
	switch imageFreshness(digest, repoDigests) {
	case freshCurrent:
		fmt.Fprintf(o.stdout, "    %s: the local image is the registry's current one (%s); no pull\n", reference, digest)
		return true
	case freshUnrecorded:
		return o.unconfirmedImage(complete, reference,
			"the local image "+localID+" carries no registry digest, so nothing says whether it is current", "keeping it")
	}
	fmt.Fprintf(o.stdout, "    %s: the registry has a newer image (%s); pulling it\n", reference, digest)
	// No deadline here, unlike the question above: the registry has just
	// answered, and a GitLab image is gigabytes that a slow link can
	// legitimately take a long time over, so no bound fits every host.
	if !o.succeeds(ctx, command{name: "docker", args: []string{"pull", reference}, stdout: o.stdout, stderr: o.stderr}) {
		if ctx.Err() != nil {
			return o.interruptedImage(ctx, complete, reference, "the pull ended")
		}
		return o.unconfirmedImage(complete, reference, "the pull failed", "keeping the local image "+localID)
	}
	// From here the tag names the image the registry does, so what follows
	// is about the image it replaced and decides nothing about this one.
	newID, ok := o.inspect(ctx, "{{.Id}}", reference)
	if !ok {
		fmt.Fprintf(o.stderr, "WARN: %s: docker could not say which image the pull brought; keeping %s\n", reference, localID)
		return true
	}
	if strings.TrimSpace(newID) == localID {
		fmt.Fprintf(o.stdout, "    %s: the pull brought no new image (%s); nothing to remove\n", reference, localID)
		return true
	}
	o.removeReplacedImage(ctx, reference, localID)
	return true
}

// unconfirmedImage says that the local image of reference could not be held
// to its registry, and returns false. what is what could not be asked; kept
// is what a run that is not complete does about it, printed after it in a
// warning, and left out of the error a complete run prints, which keeps
// nothing.
func (o *orchestrator) unconfirmedImage(complete bool, reference, what, kept string) bool {
	if complete {
		fmt.Fprintf(o.stderr, "ERROR: %s: %s\n", reference, what)
		return false
	}
	if kept != "" {
		what += "; " + kept
	}
	fmt.Fprintf(o.stderr, "WARN: %s: %s\n", reference, what)
	return false
}

// interruptedImage says that an interrupt ended the check of reference before
// what it names, and returns false. docker's failure then says nothing about
// the image or its registry, so the line names the interrupt rather than a
// registry docker could not ask, and keeps nothing.
func (o *orchestrator) interruptedImage(ctx context.Context, complete bool, reference, before string) bool {
	return o.unconfirmedImage(complete, reference, fmt.Sprintf("interrupted (%v) before %s", ctx.Err(), before), "")
}

// refuseUnconfirmedImages says why a complete run stops when an image could
// not be held to its registry, which images, and the two ways out: images the
// run can confirm, pinned by digest or by a tag with a registry docker can
// reach, the GitLab one at the release the fine-grained action table records
// so the release gate passes too, or a run that is not complete.
func (o *orchestrator) refuseUnconfirmedImages(runtime string, images []string) {
	fmt.Fprintln(o.stderr, "ERROR: this run was asked to be complete (E2E_GATE_SKIPS=true), which tests the image each tag names today, and docker could not confirm these are:")
	for _, image := range images {
		fmt.Fprintf(o.stderr, "  %s\n", image)
	}
	release := actiongrants.Table().DisplayVersion()
	fmt.Fprintln(o.stderr, "  The run stops here, before the stack starts. Either:")
	fmt.Fprintln(o.stderr, "  pin each of them by digest (GITLAB_IMAGE, GITLAB_RUNNER_IMAGE=<repository>@sha256:<digest>), which nothing asks the registry about,")
	fmt.Fprintf(o.stderr, "  or by a tag with a registry docker can reach, GitLab at the release the fine-grained action table records: GITLAB_IMAGE=gitlab/gitlab-%[1]s:%[2]s-%[1]s.0;\n", imageEdition(runtime), release)
	fmt.Fprintln(o.stderr, "  when docker cannot reach the registry at all, a tag is asked about again as soon as its image is local, so pinning both images by digest is the only complete run;")
	fmt.Fprintln(o.stderr, "  or run with E2E_GATE_SKIPS=false, which is not a complete run: it keeps such an image with a warning, and holds its skips to nothing.")
}

// removeReplacedImage removes the image a pull replaced, by its ID, unless a
// tag still names it or a container, running or stopped, was created from it.
// Removing either would take something from whoever holds it, so the image is
// kept and the reason printed, and it is kept too when docker could not say
// whether one does: removing by ID an image a single tag still names takes the
// tag with it.
func (o *orchestrator) removeReplacedImage(ctx context.Context, reference, oldID string) {
	tags, ok := o.inspect(ctx, "{{range .RepoTags}}{{println .}}{{end}}", oldID)
	if !ok {
		fmt.Fprintf(o.stderr, "WARN: %s: docker could not say which tags still name the image it replaced, %s; keeping it\n", reference, oldID)
		return
	}
	if words := strings.Fields(tags); len(words) > 0 {
		fmt.Fprintf(o.stdout, "    %s: kept the image it replaced, %s, which is still tagged %s\n", reference, oldID, strings.Join(words, " "))
		return
	}
	users, status, err := o.output(ctx, command{name: "docker", args: []string{"ps", "-a", "-q", "--filter", "ancestor=" + oldID}})
	if err != nil || status != 0 {
		fmt.Fprintf(o.stderr, "WARN: %s: docker could not say which containers use the image it replaced, %s; keeping it\n", reference, oldID)
		return
	}
	if words := strings.Fields(users); len(words) > 0 {
		fmt.Fprintf(o.stdout, "    %s: kept the image it replaced, %s, which container %s still uses\n", reference, oldID, strings.Join(words, " "))
		return
	}
	if o.succeeds(ctx, command{name: "docker", args: []string{"image", "rm", oldID}, stderr: o.stderr}) {
		fmt.Fprintf(o.stdout, "    %s: removed the image it replaced, %s\n", reference, oldID)
	} else {
		fmt.Fprintf(o.stderr, "WARN: %s: could not remove the image it replaced, %s\n", reference, oldID)
	}
}

// testedGitLabVersion returns the GitLab release the instance at the URL
// reports, read with the token provisioning wrote into the env file, as
// "<version> (revision <revision>)". It is what the run tested, whatever the
// image's tag says, and it returns "unknown" with the reason rather than fail
// the run.
func (o *orchestrator) testedGitLabVersion(ctx context.Context, gitlabURL string) string {
	envFile := o.envDockerFile()
	values, err := godotenv.Read(envFile)
	token := ""
	if err == nil {
		token = values["GITLAB_TOKEN"]
	}
	if token == "" {
		return "unknown (" + envFile + " holds no GITLAB_TOKEN to ask with)"
	}
	base := strings.TrimSuffix(gitlabURL, "/")
	answer, err := o.do(ctx, apiRequest{
		method: http.MethodGet, url: base + "/api/v4/version",
		header: privateToken(token), timeout: 30 * time.Second,
	})
	if err != nil || answer.status >= http.StatusBadRequest {
		return "unknown (GET " + base + "/api/v4/version did not answer)"
	}
	version := jsonField(answer.body, "version")
	if version == "" {
		return "unknown (GET /api/v4/version answered no version)"
	}
	revision := jsonField(answer.body, "revision")
	if revision == "" {
		revision = "unknown"
	}
	return version + " (revision " + revision + ")"
}
