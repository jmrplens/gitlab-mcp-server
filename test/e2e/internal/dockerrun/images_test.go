// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
			want := "docker buildx imagetools inspect --format {{.Manifest.Digest}} " + ceReference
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
// image can stand against its registry to what refreshImage does about it:
// what it prints, what it pulls and what it removes. A refresh never fails
// the run, so none of these returns anything.
func TestRefreshImage_LocalImage_IsPulledOnlyWhenTheTagMoved(t *testing.T) {
	pinned := "gitlab/gitlab-ce@" + ceRegistryDigest
	cases := []struct {
		name      string
		reference string
		docker    fakeDocker
		stdout    []string
		stderr    string
		pulls     int
		removals  []string
		noCalls   bool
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
			pulls:  1,
		},
		{
			name: "unreachable registry keeps the local image", reference: ceReference,
			docker: fakeDocker{localID: ceLocalID, repoDigests: ceRepoDigests, registryFails: true},
			stderr: "WARN: " + ceReference + ": docker buildx imagetools inspect could not ask the registry which image its tag names now; keeping the local image " + ceLocalID,
		},
		{
			name: "answer that is not a digest keeps the local image", reference: ceReference,
			docker: fakeDocker{localID: ceLocalID, repoDigests: ceRepoDigests, remoteDigest: "not a digest"},
			stderr: "WARN: " + ceReference + ": docker buildx imagetools inspect could not ask the registry",
		},
		{
			name: "image with no registry digest is kept", reference: ceReference,
			docker: fakeDocker{localID: ceLocalID, repoDigests: "\n", remoteDigest: ceRegistryDigest},
			stderr: "WARN: " + ceReference + ": the local image " + ceLocalID + " carries no registry digest, so nothing says whether it is current; keeping it",
		},
		{
			name: "digests docker cannot list keep the local image", reference: ceReference,
			docker: fakeDocker{localID: ceLocalID, refuses: "docker image inspect --format {{range .RepoDigests}}"},
			stderr: "WARN: " + ceReference + ": docker could not say which registry digests the local image " + ceLocalID + " carries",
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
			to.refreshImage(context.Background(), tc.reference)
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

// TestRefreshImage_Interrupted_DoesNotSayTheImageIsMissing holds a refresh
// whose context has ended to saying it was interrupted: docker's failure then
// says nothing about the image, which may well be there.
func TestRefreshImage_Interrupted_DoesNotSayTheImageIsMissing(t *testing.T) {
	to := newTestOrchestrator(t, func(command) fakeAnswer { return fakeAnswer{status: 1} })
	interrupted, cancel := context.WithCancel(context.Background())
	cancel()
	to.refreshImage(interrupted, ceReference)
	if to.out.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", to.out)
	}
	if want := "WARN: " + ceReference + ": interrupted (context canceled) before docker could say whether there is a local image\n"; to.errOut.String() != want {
		t.Errorf("stderr = %q, want %q", to.errOut, want)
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
