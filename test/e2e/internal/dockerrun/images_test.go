// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actiongrants"
)

// What the daemon and the registry answered on 2026-09-27, when both cached
// images were behind their tags: the CE image the host held, its RepoDigests
// listing (inspect ends every line with a newline and the listing with one
// more), and the digest the tag names now.
const (
	ceReference      = "gitlab/gitlab-ce:latest"
	ceLocalID        = "sha256:2558871d07c99ad1a3c00f5d486e6e39820ac1796738d8f82f0d987886c30bca"
	ceRepoDigests    = "gitlab/gitlab-ce@sha256:f7e453ff51d1910235365085fe836e4589716d26b44d99a8aa3e2c41377f034f\n\n"
	ceRegistryDigest = "sha256:9b33b45b9f42d176bada85ee5ecb81ddab7e506c435f44cd582206e284b2809c"
	eeReference      = "gitlab/gitlab-ee:latest"
	eeLocalID        = "sha256:b0f0ead69bceb941c50e33492804c1baa35c03f55a282ac90020de75b561dff4"
	eeRegistryDigest = "sha256:803e5887cd561ed49ce84c92756838d39e9bcef5c061d4399f2e1057a335cae2"
)

// ceNewID is an image ID a pull of the new CE digest would leave the tag on.
// Invented, since recording it would have meant pulling.
var ceNewID = "sha256:" + strings.Repeat("4", 64)

// fakeDocker is the daemon and the registry as one image refresh sees them.
type fakeDocker struct {
	localID, newID, repoDigests, remoteDigest string
	registryFails, pullFails, rmFails         bool
	oldTags, users                            string
	pulled                                    bool
	// refuses is the start of a command the daemon does not answer, and
	// refusesAfterPull holds it to answering until the pull.
	refuses          string
	refusesAfterPull bool
}

// answer answers the docker commands refreshImage runs.
func (d *fakeDocker) answer(c command) fakeAnswer {
	line := commandLine(c)
	switch {
	case d.refuses != "" && d.pulled == d.refusesAfterPull && strings.HasPrefix(line, d.refuses):
		return fakeAnswer{status: 1, stderr: "Cannot connect to the Docker daemon\n"}
	case strings.HasPrefix(line, "docker image inspect --format {{.Id}}"):
		switch {
		case d.pulled:
			return fakeAnswer{stdout: d.newID + "\n"}
		case d.localID != "":
			return fakeAnswer{stdout: d.localID + "\n"}
		}
		return fakeAnswer{status: 1}
	case strings.HasPrefix(line, "docker image inspect --format {{range .RepoDigests}}"):
		return fakeAnswer{stdout: d.repoDigests}
	case strings.HasPrefix(line, "docker image inspect --format {{range .RepoTags}}"):
		return fakeAnswer{stdout: d.oldTags}
	case strings.HasPrefix(line, "docker buildx imagetools inspect"):
		if d.registryFails {
			return fakeAnswer{status: 1, stderr: "registry unreachable\n"}
		}
		return fakeAnswer{stdout: d.remoteDigest}
	case strings.HasPrefix(line, "docker pull"):
		if d.pullFails {
			return fakeAnswer{status: 1}
		}
		d.pulled = true
		return fakeAnswer{}
	case strings.HasPrefix(line, "docker ps -a -q --filter ancestor="):
		return fakeAnswer{stdout: d.users}
	case strings.HasPrefix(line, "docker image rm"):
		if d.rmFails {
			return fakeAnswer{status: 1}
		}
		return fakeAnswer{}
	}
	return fakeAnswer{status: 127}
}

// matching returns the recorded commands that begin with prefix.
func matching(lines []string, prefix string) []string {
	var out []string
	for _, line := range lines {
		if strings.HasPrefix(line, prefix) {
			out = append(out, line)
		}
	}
	return out
}

// TestImageFreshness_Digests_DecideTheVerdict holds the comparison to the
// digest alone: a match under any repository name is the same image, a digest
// that only begins like the current one is another, and an image that
// carries none cannot be judged.
func TestImageFreshness_Digests_DecideTheVerdict(t *testing.T) {
	cases := []struct {
		name, repoDigests, want string
	}{
		{name: "recorded ce image is stale", repoDigests: ceRepoDigests, want: freshStale},
		{name: "digest the tag names is current", repoDigests: "gitlab/gitlab-ce@" + ceRegistryDigest + "\n\n", want: freshCurrent},
		{
			name:        "digest under another repository is the same image",
			repoDigests: "mirror.example/gitlab/gitlab-ce@sha256:" + strings.Repeat("1", 64) + "\nregistry.example/gitlab-ce@" + ceRegistryDigest + "\n",
			want:        freshCurrent,
		},
		{name: "digest that only begins like the current one", repoDigests: "gitlab/gitlab-ce@" + ceRegistryDigest + "0\n", want: freshStale},
		{name: "no listing", repoDigests: "", want: freshUnrecorded},
		{name: "one empty line", repoDigests: "\n", want: freshUnrecorded},
		{name: "two empty lines", repoDigests: "\n\n", want: freshUnrecorded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := imageFreshness(ceRegistryDigest, tc.repoDigests); got != tc.want {
				t.Fatalf("imageFreshness = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestRegistryDigest_Answers_OnlyADigestCounts holds the registry question to
// the command it asks and to accepting nothing but a sha256 digest.
func TestRegistryDigest_Answers_OnlyADigestCounts(t *testing.T) {
	cases := []struct {
		name   string
		docker fakeDocker
		want   string
		ok     bool
	}{
		{name: "digest", docker: fakeDocker{remoteDigest: ceRegistryDigest}, want: ceRegistryDigest, ok: true},
		{name: "digest and newline", docker: fakeDocker{remoteDigest: ceRegistryDigest + "\n"}, want: ceRegistryDigest, ok: true},
		{name: "empty", docker: fakeDocker{remoteDigest: ""}},
		{name: "short", docker: fakeDocker{remoteDigest: "sha256:abc"}},
		{name: "other algorithm", docker: fakeDocker{remoteDigest: "sha512:" + strings.Repeat("0", 64)}},
		{name: "two digests", docker: fakeDocker{remoteDigest: ceRegistryDigest + "\nsha256:" + strings.Repeat("0", 64)}},
		{name: "capitals", docker: fakeDocker{remoteDigest: "sha256:" + strings.Repeat("A", 64)}},
		{name: "unreachable", docker: fakeDocker{registryFails: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			docker := tc.docker
			to := newTestOrchestrator(t, docker.answer)
			got, ok := to.registryDigest(context.Background(), ceReference)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("registryDigest = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.ok)
			}
			want := "docker buildx imagetools inspect --format {{print .Manifest.Digest}} " + ceReference
			if lines := to.runner.lines(); len(lines) != 1 || lines[0] != want {
				t.Fatalf("calls = %q, want [%q]", lines, want)
			}
			if to.errOut.Len() != 0 {
				t.Fatalf("registryDigest wrote to stderr: %q", to.errOut.String())
			}
		})
	}
}

// TestRefreshImage_LocalImage_IsPulledOnlyWhenTheTagMoved holds every way an
// image can stand against its registry to what refreshImage does about it in
// a run that is not complete: what it prints, what it pulls, what it removes,
// and whether it reports the image compose will start as the one its tag
// names today. Nothing here fails such a run: an image the registry could not
// be asked about is kept with a warning, and reported unconfirmed, which only
// a complete run acts on.
func TestRefreshImage_LocalImage_IsPulledOnlyWhenTheTagMoved(t *testing.T) {
	pinned := "gitlab/gitlab-ce@" + ceRegistryDigest
	cases := []struct {
		name        string
		reference   string
		docker      fakeDocker
		stdout      []string
		stderr      string
		pulls       int
		removals    []string
		noCalls     bool
		unconfirmed bool
	}{
		{
			name: "missing image is left to compose", reference: ceReference,
			stdout: []string{"    " + ceReference + ": no local image; compose pulls it"},
		},
		{
			name: "reference pinned by digest asks nothing", reference: pinned,
			docker:  fakeDocker{localID: ceLocalID},
			stdout:  []string{"    " + pinned + ": pinned by digest, which never moves; nothing to ask the registry"},
			noCalls: true,
		},
		{
			name: "current image is not pulled", reference: eeReference,
			docker: fakeDocker{localID: eeLocalID, repoDigests: "gitlab/gitlab-ee@" + eeRegistryDigest + "\n\n", remoteDigest: eeRegistryDigest},
			stdout: []string{"    " + eeReference + ": the local image is the registry's current one (" + eeRegistryDigest + "); no pull"},
		},
		{
			name: "stale image is pulled and the old one removed", reference: ceReference,
			docker: fakeDocker{localID: ceLocalID, newID: ceNewID, repoDigests: ceRepoDigests, remoteDigest: ceRegistryDigest},
			stdout: []string{
				"    " + ceReference + ": the registry has a newer image (" + ceRegistryDigest + "); pulling it",
				"    " + ceReference + ": removed the image it replaced, " + ceLocalID,
			},
			pulls: 1, removals: []string{"docker image rm " + ceLocalID},
		},
		{
			name: "replaced image still tagged is kept", reference: ceReference,
			docker: fakeDocker{localID: ceLocalID, newID: ceNewID, repoDigests: ceRepoDigests, remoteDigest: ceRegistryDigest, oldTags: "mirror/gitlab-ce:pinned\n\n"},
			stdout: []string{"    " + ceReference + ": kept the image it replaced, " + ceLocalID + ", which is still tagged mirror/gitlab-ce:pinned"},
			pulls:  1,
		},
		{
			name: "replaced image a container uses is kept", reference: ceReference,
			docker: fakeDocker{localID: ceLocalID, newID: ceNewID, repoDigests: ceRepoDigests, remoteDigest: ceRegistryDigest, users: "abc123\n"},
			stdout: []string{"    " + ceReference + ": kept the image it replaced, " + ceLocalID + ", which container abc123 still uses"},
			pulls:  1,
		},
		{
			name: "removal that fails warns", reference: ceReference,
			docker: fakeDocker{localID: ceLocalID, newID: ceNewID, repoDigests: ceRepoDigests, remoteDigest: ceRegistryDigest, rmFails: true},
			stderr: "WARN: " + ceReference + ": could not remove the image it replaced, " + ceLocalID,
			pulls:  1, removals: []string{"docker image rm " + ceLocalID},
		},
		{
			name: "pull that brings the same image removes nothing", reference: ceReference,
			docker: fakeDocker{localID: ceLocalID, newID: ceLocalID, repoDigests: ceRepoDigests, remoteDigest: ceRegistryDigest},
			stdout: []string{"    " + ceReference + ": the pull brought no new image (" + ceLocalID + "); nothing to remove"},
			pulls:  1,
		},
		{
			name: "failed pull keeps the local image", reference: ceReference,
			docker: fakeDocker{localID: ceLocalID, repoDigests: ceRepoDigests, remoteDigest: ceRegistryDigest, pullFails: true},
			stderr: "WARN: " + ceReference + ": the pull failed; keeping the local image " + ceLocalID,
			pulls:  1, unconfirmed: true,
		},
		{
			name: "unreachable registry keeps the local image", reference: ceReference,
			docker:      fakeDocker{localID: ceLocalID, repoDigests: ceRepoDigests, registryFails: true},
			stderr:      "WARN: " + ceReference + ": docker buildx imagetools inspect could not ask the registry which image its tag names now; keeping the local image " + ceLocalID,
			unconfirmed: true,
		},
		{
			name: "answer that is not a digest keeps the local image", reference: ceReference,
			docker:      fakeDocker{localID: ceLocalID, repoDigests: ceRepoDigests, remoteDigest: "not a digest"},
			stderr:      "WARN: " + ceReference + ": docker buildx imagetools inspect could not ask the registry",
			unconfirmed: true,
		},
		{
			name: "image with no registry digest is kept", reference: ceReference,
			docker:      fakeDocker{localID: ceLocalID, repoDigests: "\n", remoteDigest: ceRegistryDigest},
			stderr:      "WARN: " + ceReference + ": the local image " + ceLocalID + " carries no registry digest, so nothing says whether it is current; keeping it",
			unconfirmed: true,
		},
		{
			name: "digests docker cannot list keep the local image", reference: ceReference,
			docker:      fakeDocker{localID: ceLocalID, refuses: "docker image inspect --format {{range .RepoDigests}}"},
			stderr:      "WARN: " + ceReference + ": docker could not say which registry digests the local image " + ceLocalID + " carries",
			unconfirmed: true,
		},
		{
			name: "new image docker cannot name keeps the old one", reference: ceReference,
			docker: fakeDocker{
				localID: ceLocalID, newID: ceNewID, repoDigests: ceRepoDigests, remoteDigest: ceRegistryDigest,
				refuses: "docker image inspect --format {{.Id}}", refusesAfterPull: true,
			},
			stderr: "WARN: " + ceReference + ": docker could not say which image the pull brought; keeping " + ceLocalID,
			pulls:  1,
		},
		{
			name: "tags docker cannot list keep the old image", reference: ceReference,
			docker: fakeDocker{
				localID: ceLocalID, newID: ceNewID, repoDigests: ceRepoDigests, remoteDigest: ceRegistryDigest,
				refuses: "docker image inspect --format {{range .RepoTags}}", refusesAfterPull: true,
			},
			stderr: "WARN: " + ceReference + ": docker could not say which tags still name the image it replaced, " + ceLocalID + "; keeping it",
			pulls:  1,
		},
		{
			name: "containers docker cannot list keep the old image", reference: ceReference,
			docker: fakeDocker{
				localID: ceLocalID, newID: ceNewID, repoDigests: ceRepoDigests, remoteDigest: ceRegistryDigest,
				refuses: "docker ps -a", refusesAfterPull: true,
			},
			stderr: "WARN: " + ceReference + ": docker could not say which containers use the image it replaced, " + ceLocalID + "; keeping it",
			pulls:  1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			docker := tc.docker
			to := newTestOrchestrator(t, docker.answer)
			if got := to.refreshImage(context.Background(), tc.reference, false); got == tc.unconfirmed {
				t.Errorf("refreshImage reported the image current = %t, want %t", got, !tc.unconfirmed)
			}
			lines := to.runner.lines()
			if tc.noCalls && len(lines) != 0 {
				t.Fatalf("calls = %q, want none", lines)
			}
			assertOutput(t, to, tc.stdout, tc.stderr)
			if got := len(matching(lines, "docker pull "+tc.reference)); got != tc.pulls {
				t.Errorf("pulls = %d, want %d", got, tc.pulls)
			}
			if got := matching(lines, "docker image rm"); strings.Join(got, "|") != strings.Join(tc.removals, "|") {
				t.Errorf("removals = %q, want %q", got, tc.removals)
			}
		})
	}
}

// TestRefreshImage_CompleteRun_UnconfirmedImageIsAnError holds the refresh a
// complete run asks for (issue 2144) to the same verdicts with another
// severity: every way the registry could not confirm the local image is an
// ERROR naming the image and what could not be asked, with nothing said about
// keeping it, since the run stops; every way it was confirmed, or the image
// left to compose to pull, says what a run that is not complete says, a
// removal that went wrong after a pull included, which leaves the tag on the
// current image whatever it says about the old one.
func TestRefreshImage_CompleteRun_UnconfirmedImageIsAnError(t *testing.T) {
	pinned := "gitlab/gitlab-runner@" + eeRegistryDigest
	cases := []struct {
		name      string
		reference string
		docker    fakeDocker
		stdout    string
		stderr    string
		current   bool
	}{
		{
			name: "unreachable registry", reference: ceReference,
			docker: fakeDocker{localID: ceLocalID, repoDigests: ceRepoDigests, registryFails: true},
			stderr: "ERROR: " + ceReference + ": docker buildx imagetools inspect could not ask the registry which image its tag names now\n",
		},
		{
			name: "answer that is not a digest", reference: ceReference,
			docker: fakeDocker{localID: ceLocalID, repoDigests: ceRepoDigests, remoteDigest: "not a digest"},
			stderr: "ERROR: " + ceReference + ": docker buildx imagetools inspect could not ask the registry which image its tag names now\n",
		},
		{
			name: "image with no registry digest", reference: ceReference,
			docker: fakeDocker{localID: ceLocalID, repoDigests: "\n", remoteDigest: ceRegistryDigest},
			stderr: "ERROR: " + ceReference + ": the local image " + ceLocalID + " carries no registry digest, so nothing says whether it is current\n",
		},
		{
			name: "digests docker cannot list", reference: ceReference,
			docker: fakeDocker{localID: ceLocalID, refuses: "docker image inspect --format {{range .RepoDigests}}"},
			stderr: "ERROR: " + ceReference + ": docker could not say which registry digests the local image " + ceLocalID + " carries, so nothing says whether it is current\n",
		},
		{
			name: "failed pull", reference: ceReference,
			docker: fakeDocker{localID: ceLocalID, repoDigests: ceRepoDigests, remoteDigest: ceRegistryDigest, pullFails: true},
			stderr: "ERROR: " + ceReference + ": the pull failed\n",
		},
		{
			name: "current image", reference: eeReference,
			docker:  fakeDocker{localID: eeLocalID, repoDigests: "gitlab/gitlab-ee@" + eeRegistryDigest + "\n\n", remoteDigest: eeRegistryDigest},
			stdout:  "    " + eeReference + ": the local image is the registry's current one (" + eeRegistryDigest + "); no pull\n",
			current: true,
		},
		{
			name: "missing image", reference: ceReference,
			stdout:  "    " + ceReference + ": no local image; compose pulls it\n",
			current: true,
		},
		{
			name: "reference pinned by digest", reference: pinned,
			stdout:  "    " + pinned + ": pinned by digest, which never moves; nothing to ask the registry\n",
			current: true,
		},
		{
			name: "pulled image whose old one could not be removed", reference: ceReference,
			docker:  fakeDocker{localID: ceLocalID, newID: ceNewID, repoDigests: ceRepoDigests, remoteDigest: ceRegistryDigest, rmFails: true},
			stderr:  "WARN: " + ceReference + ": could not remove the image it replaced, " + ceLocalID + "\n",
			current: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			docker := tc.docker
			to := newTestOrchestrator(t, docker.answer)
			if got := to.refreshImage(context.Background(), tc.reference, true); got != tc.current {
				t.Errorf("refreshImage reported the image current = %t, want %t", got, tc.current)
			}
			if !strings.HasSuffix(to.out.String(), tc.stdout) {
				t.Errorf("stdout = %q, want it to end with %q", to.out, tc.stdout)
			}
			if to.errOut.String() != tc.stderr {
				t.Errorf("stderr = %q, want %q", to.errOut, tc.stderr)
			}
		})
	}
}

// TestRefuseUnconfirmedImages_CompleteRun_NamesBothWaysOut holds the refusal a
// complete run ends with when an image could not be confirmed to what issue
// 2144 asks of it: why a complete run stops, each image it could not confirm,
// the pin by digest, the tag of the release the fine-grained action table
// records with a registry docker can reach, spelled for the run's runtime,
// and the run that is not complete.
func TestRefuseUnconfirmedImages_CompleteRun_NamesBothWaysOut(t *testing.T) {
	release := actiongrants.Table().DisplayVersion()
	cases := []struct {
		name, runtime, edition string
		images                 []string
	}{
		{name: "ee-free GitLab image", runtime: "ee-free", edition: "ee", images: []string{eeReference}},
		{name: "ee GitLab image", runtime: "ee", edition: "ee", images: []string{eeReference}},
		{name: "ce GitLab and runner images", runtime: "ce", edition: "ce", images: []string{ceReference, "gitlab/gitlab-runner:latest"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, nil)
			to.refuseUnconfirmedImages(tc.runtime, tc.images)
			if to.out.Len() != 0 {
				t.Errorf("stdout = %q, want nothing", to.out)
			}
			wanted := []string{
				"ERROR: this run was asked to be complete (E2E_GATE_SKIPS=true), which tests the image each tag names today, and docker could not confirm",
				"before the stack starts",
				"by digest",
				"GITLAB_IMAGE=gitlab/gitlab-" + tc.edition + ":" + release + "-" + tc.edition + ".0",
				"a registry docker can reach",
				"when docker cannot reach the registry at all, a tag is asked about again as soon as its image is local, so pinning both images by digest is the only complete run",
				"GITLAB_RUNNER_IMAGE",
				"E2E_GATE_SKIPS=false, which is not a complete run",
			}
			for _, image := range tc.images {
				wanted = append(wanted, "  "+image+"\n")
			}
			assertLines(t, to.errOut.String(), wanted, nil)
		})
	}
}

// TestRefreshImage_Interrupted_DoesNotSayTheImageIsMissing holds a refresh
// whose context has ended to saying it was interrupted, and to reporting the
// image unconfirmed: docker's failure then says nothing about the image, which
// may well be there, and a complete run must not take it for one compose would
// pull. A complete run says the same as an ERROR.
func TestRefreshImage_Interrupted_DoesNotSayTheImageIsMissing(t *testing.T) {
	cases := []struct {
		name     string
		complete bool
		prefix   string
	}{
		{name: "run that is not complete", prefix: "WARN: "},
		{name: "complete run", complete: true, prefix: "ERROR: "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, func(command) fakeAnswer { return fakeAnswer{status: 1} })
			interrupted, cancel := context.WithCancel(context.Background())
			cancel()
			if to.refreshImage(interrupted, ceReference, tc.complete) {
				t.Error("refreshImage reported an image it could not ask about as current")
			}
			if to.out.Len() != 0 {
				t.Errorf("stdout = %q, want nothing", to.out)
			}
			if want := tc.prefix + ceReference + ": interrupted (context canceled) before docker could say whether there is a local image\n"; to.errOut.String() != want {
				t.Errorf("stderr = %q, want %q", to.errOut, want)
			}
		})
	}
}

// TestRefreshImage_InterruptedLater_NamesTheInterruptNotTheRegistry holds a
// refresh that an interrupt ends after the local image was found to saying it
// was interrupted, at whichever docker call that happened, rather than taking
// docker's failure for a registry it could not ask or a pull that failed. A
// complete run says the same as an ERROR, and neither keeps anything.
func TestRefreshImage_InterruptedLater_NamesTheInterruptNotTheRegistry(t *testing.T) {
	stages := []struct {
		name, at, before string
	}{
		{name: "digest listing", at: "docker image inspect --format {{range .RepoDigests}}", before: "docker could say which registry digests the local image " + ceLocalID + " carries"},
		{name: "registry", at: "docker buildx imagetools inspect", before: "the registry could say which image its tag names now"},
		{name: "pull", at: "docker pull", before: "the pull ended"},
	}
	runs := []struct {
		name     string
		complete bool
		prefix   string
	}{
		{name: "run that is not complete", prefix: "WARN: "},
		{name: "complete run", complete: true, prefix: "ERROR: "},
	}
	for _, stage := range stages {
		for _, run := range runs {
			t.Run(stage.name+", "+run.name, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				docker := fakeDocker{localID: ceLocalID, newID: ceNewID, repoDigests: ceRepoDigests, remoteDigest: ceRegistryDigest}
				to := newTestOrchestrator(t, func(c command) fakeAnswer {
					if strings.HasPrefix(commandLine(c), stage.at) {
						cancel()
						return fakeAnswer{status: 1}
					}
					return docker.answer(c)
				})
				if to.refreshImage(ctx, ceReference, run.complete) {
					t.Error("refreshImage reported an image whose check was interrupted as current")
				}
				want := run.prefix + ceReference + ": interrupted (context canceled) before " + stage.before + "\n"
				if !strings.HasSuffix(to.errOut.String(), want) {
					t.Errorf("stderr = %q, want it to end with %q", to.errOut, want)
				}
				assertLines(t, to.errOut.String(), nil, []string{"could not ask the registry", "the pull failed", "keeping"})
			})
		}
	}
}

// TestHoldImages_Interrupted_StopsWithoutTheRefusal holds an interrupt during
// the image check to stopping the run there with 1 and saying it was
// interrupted, without the refusal a complete run gives an image the registry
// could not confirm, which would read a cancellation as a registry problem,
// and without asking about the runner image.
func TestHoldImages_Interrupted_StopsWithoutTheRefusal(t *testing.T) {
	for _, complete := range []bool{false, true} {
		t.Run(fmt.Sprintf("complete=%t", complete), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			docker := fakeDocker{localID: ceLocalID, repoDigests: ceRepoDigests}
			to := newTestOrchestrator(t, func(c command) fakeAnswer {
				if strings.HasPrefix(commandLine(c), "docker buildx imagetools inspect") {
					cancel()
					return fakeAnswer{status: 1}
				}
				return docker.answer(c)
			})
			cfg := to.testConfig(t)
			cfg.complete = complete
			if got := to.holdImages(ctx, cfg); got != 1 {
				t.Errorf("holdImages = %d, want 1", got)
			}
			assertLines(t, to.errOut.String(),
				[]string{"ERROR: interrupted (context canceled) while checking the images against their registry; the run stops before the stack starts\n"},
				[]string{"asked to be complete", "pin each of them by digest", cfg.runnerImage})
		})
	}
}

// assertOutput checks that every stdout line was printed and that stderr
// holds the text given, or nothing when none is given.
func assertOutput(t *testing.T, to *testOrchestrator, stdout []string, stderr string) {
	t.Helper()
	for _, want := range stdout {
		if !strings.Contains(to.out.String(), want+"\n") {
			t.Errorf("stdout = %q, want a line %q", to.out.String(), want)
		}
	}
	if stderr == "" && to.errOut.Len() != 0 {
		t.Errorf("stderr = %q, want nothing", to.errOut.String())
	}
	if stderr != "" && !strings.Contains(to.errOut.String(), stderr) {
		t.Errorf("stderr = %q, want %q", to.errOut.String(), stderr)
	}
}

// TestTestedGitLabVersion_Instance_IsAskedWithTheProvisionedToken holds the
// version line to what the instance reports, and to "unknown" with a reason
// whenever it cannot be read, which never fails the run.
func TestTestedGitLabVersion_Instance_IsAskedWithTheProvisionedToken(t *testing.T) {
	cases := []struct {
		name   string
		env    string
		status int
		body   string
		want   string
		noAsk  bool
		noFile bool
		prefix bool
	}{
		{name: "version and revision", env: "GITLAB_TOKEN=glpat-e2e\n", status: 200, body: `{"version":"19.6.0-ee","revision":"abc123"}`, want: "19.6.0-ee (revision abc123)"},
		{name: "missing revision", env: "GITLAB_TOKEN=glpat-e2e\n", status: 200, body: `{"version":"19.6.0"}`, want: "19.6.0 (revision unknown)"},
		{name: "refused", env: "GITLAB_TOKEN=glpat-e2e\n", status: 401, body: `{}`, want: "unknown (GET ", prefix: true},
		{name: "no version", env: "GITLAB_TOKEN=glpat-e2e\n", status: 200, body: `{"revision":"abc"}`, want: "unknown (GET /api/v4/version answered no version)"},
		{name: "no token", env: "GITLAB_URL=http://x\n", want: "unknown (", prefix: true, noAsk: true},
		{name: "no file", noFile: true, want: "unknown (", prefix: true, noAsk: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			asked := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked++
				if r.URL.Path != "/api/v4/version" || r.Header.Get("Private-Token") != "glpat-e2e" {
					t.Errorf("asked %s with token %q", r.URL.Path, r.Header.Get("Private-Token"))
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			to := newTestOrchestrator(t, nil)
			if !tc.noFile {
				writeFile(t, to.envDockerFile(), tc.env)
			}
			got := to.testedGitLabVersion(context.Background(), server.URL+"/")
			if (tc.prefix && !strings.HasPrefix(got, tc.want)) || (!tc.prefix && got != tc.want) {
				t.Fatalf("testedGitLabVersion = %q, want %q", got, tc.want)
			}
			if tc.noAsk && asked != 0 {
				t.Fatalf("the instance was asked %d times", asked)
			}
		})
	}
}

// writeFile writes a file and the directories above it.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
