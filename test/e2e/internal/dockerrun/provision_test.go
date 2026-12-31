// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// usageExport is the head of GitLab's license usage export as a licensed
// instance writes it, with the key in the row the provisioning reads.
const usageExport = "License Key,\"eyJkYXRhIjoiYWJj\nZGVm\"\n" +
	"Email,admin@example.com\n" +
	"License Start Date,2026-01-01\n" +
	"\n" +
	"Date,Billable User Count\n" +
	"2026-12-01,3\n"

// TestLicenseKeyFromExport_Rows_GiveTheKeyOrNothing holds the export reader
// to the License Key row's second field, a quoted field over two lines
// included, and to nothing when no row carries one.
func TestLicenseKeyFromExport_Rows_GiveTheKeyOrNothing(t *testing.T) {
	cases := []struct {
		name, export, want string
	}{
		{name: "export", export: usageExport, want: "eyJkYXRhIjoiYWJj\nZGVm"},
		{name: "spaces around the key", export: "License Key,  abc  \n", want: "abc"},
		{name: "row without a value", export: "License Key\nEmail,x\n", want: ""},
		{name: "no such row", export: "Email,x\nDate,Count\n", want: ""},
		{name: "empty", export: "", want: ""},
		{name: "stray quote", export: "Email,a\"b\nLicense Key,k\n", want: "k"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := licenseKeyFromExport([]byte(tc.export)); got != tc.want {
				t.Fatalf("licenseKeyFromExport = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestPurlTypesSetting_Settings_ReportTheValueAsJSON holds the read-back of
// the package metadata setting to its JSON however it is spaced, null when
// left out, and nothing when the body is not an object.
func TestPurlTypesSetting_Settings_ReportTheValueAsJSON(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{name: "empty list", body: `{"package_metadata_purl_types":[]}`, want: "[]"},
		{name: "empty list with a space", body: `{"package_metadata_purl_types":[ ]}`, want: "[]"},
		{name: "list", body: `{"package_metadata_purl_types":[1,2]}`, want: "[1,2]"},
		{name: "list over lines", body: "{\"package_metadata_purl_types\": [\n  1,\n  2\n]}", want: "[1,2]"},
		{name: "null", body: `{"package_metadata_purl_types": null}`, want: "null"},
		{name: "left out", body: `{"other":1}`, want: "null"},
		{name: "not an object", body: `[]`, want: "nothing"},
		{name: "not JSON", body: `<html>`, want: "nothing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := purlTypesSetting([]byte(tc.body)); got != tc.want {
				t.Fatalf("purlTypesSetting = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestSeedSlots_Consumers_NameTheirVariablesAndObjects holds the two
// spellings a seed consumer slot contributes, which
// test/e2e/internal/fixture/seeds.go reads back.
func TestSeedSlots_Consumers_NameTheirVariablesAndObjects(t *testing.T) {
	cases := []struct{ slot, suffix, infix string }{
		{"common:individual", "_COMMON_INDIVIDUAL", "common-individual"},
		{"common:meta", "_COMMON_META", "common-meta"},
		{"ee:dynamic-x", "_EE_DYNAMIC_X", "ee-dynamic-x"},
	}
	for _, tc := range cases {
		t.Run(tc.slot, func(t *testing.T) {
			if got := seedSlotSuffix(tc.slot); got != tc.suffix {
				t.Fatalf("seedSlotSuffix = %q, want %q", got, tc.suffix)
			}
			if got := seedSlotInfix(tc.slot); got != tc.infix {
				t.Fatalf("seedSlotInfix = %q, want %q", got, tc.infix)
			}
		})
	}
}

// TestSettingReaders_Values_FollowTheProvisioningsRules holds the switch and
// number readers to the values the shell accepted.
func TestSettingReaders_Values_FollowTheProvisioningsRules(t *testing.T) {
	for _, value := range []string{"1", "true", "YES", "y", "On"} {
		t.Run("true "+value, func(t *testing.T) {
			if !normalizeBool(value) {
				t.Fatalf("normalizeBool(%q) = false", value)
			}
		})
	}
	for _, value := range []string{"", "0", "false", "enabled"} {
		t.Run("false "+value, func(t *testing.T) {
			if normalizeBool(value) {
				t.Fatalf("normalizeBool(%q) = true", value)
			}
		})
	}
	to := newTestOrchestrator(t, nil)
	for value, want := range map[string]int{"": 30, "x": 30, "0": 30, "-2": 30, "4": 4} {
		t.Run("int "+value, func(t *testing.T) {
			to.set("N", value)
			if got := to.intSetting("N", 30); got != want {
				t.Fatalf("intSetting(%q) = %d, want %d", value, got, want)
			}
		})
	}
	if capitalize("") != "" || capitalize("iterations") != "Iterations" {
		t.Fatal("capitalize")
	}
	if orUnknown(nil) != "unknown" || orUnknown([]byte("b")) != "b" {
		t.Fatal("orUnknown")
	}
}

// seedDocker answers the docker commands provisioning runs inside the
// stack: the Rails snippets print what the real ones print, and every other
// command succeeds.
func seedDocker(c command) fakeAnswer {
	line := commandLine(c)
	switch {
	case strings.Contains(line, "migration_context"):
		return fakeAnswer{stdout: "20261201000000\n"}
	case strings.Contains(line, "E2eSeededBatchedMigration"):
		return fakeAnswer{stdout: "warning: noise\nE2E_BATCHED_MIGRATION_ID=42\n"}
	case strings.Contains(line, "Search::Zoekt::Node"):
		return fakeAnswer{stdout: "E2E_ZOEKT_NODE_ID=9\n"}
	case strings.Contains(line, "Feature.enable"):
		return fakeAnswer{stdout: "OK\n"}
	}
	return fakeAnswer{}
}

// TestProvisionGitLab_EEWithActivationCode_SeedsEverythingAndCachesTheLicense
// holds a licensed provisioning to verifying the license the activation code
// produced and caching it, turning the package metadata sync off, writing
// the env file, and seeding every fixture the suite reads.
func TestProvisionGitLab_EEWithActivationCode_SeedsEverythingAndCachesTheLicense(t *testing.T) {
	stub := &stubInstance{licensePlan: "ultimate", export: usageExport}
	server := httptest.NewServer(stub)
	defer server.Close()
	to := newTestOrchestrator(t, seedDocker)
	to.set("GITLAB_ACTIVATION_CODE", activation)
	cfg, _ := to.resolve([]string{"ee", "./x/"})
	cfg.gitlabURL = server.URL
	if err := to.provisionGitLab(context.Background(), cfg); err != nil {
		t.Fatalf("provisionGitLab: %v\n%s", err, to.out)
	}
	cached, _ := os.ReadFile(to.licenseCacheFile())
	if string(cached) != "eyJkYXRhIjoiYWJj\nZGVm" {
		t.Fatalf("cached license = %q", cached)
	}
	env, _ := os.ReadFile(to.envDockerFile())
	assertLines(t, string(env), []string{
		"GITLAB_URL=" + server.URL + "\n", "GITLAB_TOKEN=glpat-e2e\n", "GITLAB_ENTERPRISE=true\n", "E2E_ROOT_TOKEN=root-oauth\n",
		"E2E_DB_MIGRATION_VERSION=20261201000000\n", "E2E_BATCHED_MIGRATION_ID=42\n", "E2E_ZOEKT_NODE_ID=9\n",
		"E2E_PENDING_APPROVE_USER_ID=7\n", "E2E_PENDING_REJECT_USER_ID_COMMON_DYNAMIC=7\n",
		"E2E_REGISTRY_PROJECT=e2e-tester/e2e-registry-seed\n", "E2E_REGISTRY_PROJECT_COMMON_META=e2e-tester/e2e-registry-seed-common-meta\n",
	}, nil)
	lines := to.runner.lines()
	assertCommands(t, lines,
		"docker pull busybox:stable",
		"docker push localhost:5050/e2e-tester/e2e-registry-seed-common-individual:seed-b",
		"exec -T gitlab gitlab-psql -c DELETE FROM schema_migrations WHERE version='20261201000000'",
		"User.where(id: [7,7,7,7,7,7,7,7]).update_all(state: 'blocked_pending_approval')",
		"Feature.enable(:iterations)",
	)
	for _, c := range to.runner.calls {
		if slices.Contains(c.args, "busybox:stable") {
			if config, _ := envValue(c, "DOCKER_CONFIG"); config == "" {
				t.Errorf("%q ran without its scratch DOCKER_CONFIG", commandLine(c))
			}
		}
	}
	if !slices.Contains(stub.seen(), "GET /api/v4/license/usage_export.csv") {
		t.Error("the license was not exported for the cache")
	}
}

// TestProvisionGitLab_EEWithLegacyKey_InstallsIt holds a legacy key to being
// installed when the instance holds no license, and to the error naming the
// sources when there is neither key nor code.
func TestProvisionGitLab_EEWithLegacyKey_InstallsIt(t *testing.T) {
	stub := &stubInstance{}
	server := httptest.NewServer(stub)
	defer server.Close()
	to := newTestOrchestrator(t, seedDocker)
	to.lookPath = func(string) (string, error) { return "", os.ErrNotExist }
	cfg, _ := to.resolve([]string{"ee", "./x/"})
	cfg.gitlabURL = server.URL

	err := to.provisionGitLab(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "GITLAB_ENTERPRISE=true requires ENTERPRISE_LICENSE, GITLAB_ACTIVATION_CODE, or test/e2e/.enterprise-license") {
		t.Fatalf("provisionGitLab without a license = %v", err)
	}

	to.set("ENTERPRISE_LICENSE", legacyKey)
	if err = to.provisionGitLab(context.Background(), cfg); err != nil {
		t.Fatalf("provisionGitLab: %v", err)
	}
	if !slices.Contains(stub.seen(), "POST /api/v4/license") || !strings.Contains(to.out.String(), "Installing Enterprise license from ENTERPRISE_LICENSE") {
		t.Fatalf("the key was not installed:\n%s", to.out)
	}
	if !strings.Contains(to.out.String(), "docker CLI not found; skipping registry image seeding") {
		t.Fatalf("stdout does not say the seeds were skipped:\n%s", to.out)
	}
}

// TestProvisionGitLab_EEFree_InstallsNoLicense holds the runtime without a
// license to having none, on a machine whose settings carry one in every way
// they can: nothing asks for or installs it, no licensed feature or seed is set
// up, and the env file says the instance is not licensed.
func TestProvisionGitLab_EEFree_InstallsNoLicense(t *testing.T) {
	stub := &stubInstance{}
	server := httptest.NewServer(stub)
	defer server.Close()
	to := newTestOrchestrator(t, seedDocker)
	to.set("GITLAB_ENTERPRISE", "true")
	to.set("ENTERPRISE_LICENSE", legacyKey)
	to.set("GITLAB_ACTIVATION_CODE", activation)
	writeFile(t, filepath.Join(to.root, defaultLicenseCache), "a license")
	cfg, _ := to.resolve([]string{"ee-free", "./x/"})
	cfg.gitlabURL = server.URL
	if err := to.provisionGitLab(context.Background(), cfg); err != nil {
		t.Fatalf("provisionGitLab: %v\n%s", err, to.out)
	}
	for _, request := range stub.seen() {
		if strings.Contains(request, "/api/v4/license") {
			t.Errorf("the run without a license sent %q", request)
		}
	}
	env, _ := os.ReadFile(to.envDockerFile())
	assertLines(t, string(env), []string{"GITLAB_ENTERPRISE=false\n", "E2E_BATCHED_MIGRATION_ID=42\n"}, []string{"E2E_ZOEKT_NODE_ID"})
	for _, line := range to.runner.lines() {
		if strings.Contains(line, "Feature.enable(:iterations)") {
			t.Errorf("the run without a license enabled a licensed feature: %q", line)
		}
	}
}

// TestProvisionGitLab_EEWithWrappedOrMistypedCode_MatchesTheContainer holds
// provisioning to the code the container was started with: one read through
// its quotes is the code GitLab activated with and not a legacy key to
// install, and one that is no code was never handed over, so nothing waits for
// the activation it cannot bring.
func TestProvisionGitLab_EEWithWrappedOrMistypedCode_MatchesTheContainer(t *testing.T) {
	provision := func(t *testing.T, stub *stubInstance, key, value string) (*testOrchestrator, error) {
		t.Helper()
		to := newTestOrchestrator(t, seedDocker)
		to.http = &http.Client{Transport: handlerTransport{stub}}
		to.lookPath = func(string) (string, error) { return "", os.ErrNotExist }
		to.set(key, value)
		cfg, _ := to.resolve([]string{"ee", "./x/"})
		cfg.gitlabURL = "http://gitlab.invalid"
		return to, to.provisionGitLab(context.Background(), cfg)
	}
	t.Run("quoted", func(t *testing.T) {
		stub := &stubInstance{licensePlan: "ultimate", export: usageExport}
		to, err := provision(t, stub, "ENTERPRISE_LICENSE", " '"+activation+"' ")
		if err != nil {
			t.Fatalf("provisionGitLab: %v", err)
		}
		if to.cachedLicense() == "" || slices.Contains(stub.seen(), "POST /api/v4/license") {
			t.Fatalf("the code was not read as one:\n%s", to.out)
		}
	})
	t.Run("mistyped", func(t *testing.T) {
		to, err := provision(t, &stubInstance{}, "GITLAB_ACTIVATION_CODE", "mistyped")
		if err == nil || !strings.Contains(err.Error(), "requires ENTERPRISE_LICENSE, GITLAB_ACTIVATION_CODE") || len(to.slept) != 0 {
			t.Fatalf("provisionGitLab = %v after %d waits, want the refusal at once", err, len(to.slept))
		}
	})
}

// TestWaitForLicense_InstanceThatHangs_IsGivenUpOnTime holds the wait for an
// activation to the time it names, whether the instance refuses each question
// or holds it: the questions are part of it, each with its own retries.
func TestWaitForLicense_InstanceThatHangs_IsGivenUpOnTime(t *testing.T) {
	for name, transport := range map[string]http.RoundTripper{"refuses": refusingTransport{}, "hangs": silentTransport{}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				to := newTestOrchestrator(t, nil)
				to.onTheBubblesClock(transport)
				p := &provisioning{o: to.orchestrator, cfg: to.testConfig(t), base: "http://gitlab.invalid", rootToken: "t"}
				start := time.Now()
				if p.waitForLicense(context.Background(), "activation code") {
					t.Fatal("an instance that answered nothing is licensed")
				}
				if took := time.Since(start); took != licenseTimeout {
					t.Fatalf("the wait took %v, want %v", took, licenseTimeout)
				}
				assertLines(t, to.out.String(), []string{"Waiting for Enterprise license from activation code ("}, nil)
			})
		})
	}
}

// TestWaitForLicense_PlanThatComes_EndsTheWait holds the wait to ending the
// first time the instance reports a plan.
func TestWaitForLicense_PlanThatComes_EndsTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		unlicensed, licensed, start := &stubInstance{}, &stubInstance{licensePlan: "ultimate"}, time.Now()
		to := newTestOrchestrator(t, nil)
		to.onTheBubblesClock(handlerTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if time.Since(start) < 25*time.Second {
				unlicensed.ServeHTTP(w, r)
				return
			}
			licensed.ServeHTTP(w, r)
		})})
		p := &provisioning{o: to.orchestrator, cfg: to.testConfig(t), base: "http://gitlab.invalid", rootToken: "t"}
		if !p.waitForLicense(context.Background(), "activation code") {
			t.Fatal("a licensed instance was given up")
		}
		assertLines(t, to.out.String(), []string{"(20s of 240s), asked every 10s...", "Enterprise license active (plan: ultimate)"}, []string{"(30s of"})
	})
}

// TestWriteEnvFile_FileOthersCouldRead_IsTheOwnersAlone holds the file the
// run's tokens are written to, to its owner, when one an earlier
// orchestrator left is readable by everyone.
func TestWriteEnvFile_FileOthersCouldRead_IsTheOwnersAlone(t *testing.T) {
	to := newTestOrchestrator(t, nil)
	path := to.envDockerFile()
	writeFile(t, path, "GITLAB_TOKEN=old\n")
	if err := os.Chmod(path, 0o644); err != nil { // #nosec G302 -- the readable file is the case.
		t.Fatal(err)
	}
	p := &provisioning{o: to.orchestrator, cfg: to.testConfig(t), envFile: path, pat: "glpat-new"}
	if err := p.writeEnvFile(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 && os.PathSeparator == '/' {
		t.Fatalf("mode = %v, want the owner alone", mode)
	}
	content, _ := os.ReadFile(path)
	assertLines(t, string(content), []string{"GITLAB_TOKEN=glpat-new\n"}, []string{"old"})
}

// appendRootVariable names the root of the orchestrator the test below runs
// again in a child process, where the size of every file it writes is
// limited.
const appendRootVariable = "DOCKERRUN_TEST_APPEND_ROOT"

// TestAppendEnv_WriteCutShort_LeavesTheFileAsItWas holds an append that fails
// part way to leaving the env file as it was, with nothing beside it: a
// complete line it left would name a seed whose caller has already been told
// the append failed, and has taken the seed back. The write is cut short by
// the file size limit of a child process, after the first line and inside
// the second.
func TestAppendEnv_WriteCutShort_LeavesTheFileAsItWas(t *testing.T) {
	if root := os.Getenv(appendRootVariable); root != "" {
		to := newTestOrchestrator(t, nil)
		to.root = root
		if to.appendEnv("E2E_DB_MIGRATION_VERSION=20261201000000", "E2E_LONG="+strings.Repeat("x", 8<<20)) {
			t.Fatal("appendEnv reported a write cut short as done")
		}
		assertLines(t, to.errOut.String(), []string{"WARN: could not write " + envDockerDisplay + ": "}, nil)
		return
	}
	if _, err := exec.LookPath("sh"); err != nil || os.PathSeparator != '/' {
		t.Skip("no file size limit to set on this host")
	}
	to := newTestOrchestrator(t, nil)
	path := to.envDockerFile()
	writeFile(t, path, "E2E_MODE=docker\n")
	// 2 or 4 MiB, as the shell counts a block: short of the second line, and
	// past the coverage data a test binary built with -cover writes as it
	// ends, which the limit holds as well.
	child := exec.CommandContext(t.Context(), "sh", "-c", `ulimit -f 4096 && exec "$0" "$@"`, os.Args[0], "-test.run=^"+t.Name()+"$") // #nosec G204,G702 -- this test binary.
	child.Env = append(os.Environ(), appendRootVariable+"="+to.root)
	if out, err := child.CombinedOutput(); err != nil {
		t.Errorf("the append under a file size limit: %v\n%s", err, out)
	}
	if content, _ := os.ReadFile(path); string(content) != "E2E_MODE=docker\n" {
		t.Errorf("the env file holds %d bytes, beginning %.80q, want it as it was", len(content), content)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("the env file's directory holds %v, want the file alone", entries)
	}
}

// TestSeedMigrations_VersionNobodyLearns_PutsTheRowBack holds the migration
// row deleted for the mark scenario to being put back when the scenario will
// never learn its version, on a context the run's end does not cancel, and a
// row that could not be put back to being said.
func TestSeedMigrations_VersionNobodyLearns_PutsTheRowBack(t *testing.T) {
	const restore = "gitlab-psql -c INSERT INTO schema_migrations (version) VALUES ('20261201000000') ON CONFLICT DO NOTHING"
	cases := []struct {
		name         string
		envHeld      bool
		failing      string
		wantsRestore bool
		warned       string
	}{
		{name: "exported"},
		{name: "env file that cannot be written", envHeld: true, wantsRestore: true},
		{name: "delete that failed", failing: "DELETE FROM", wantsRestore: true},
		{name: "row that cannot be put back", envHeld: true, failing: "INSERT INTO", wantsRestore: true, warned: "could not put schema_migrations row 20261201000000 back"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, func(c command) fakeAnswer {
				if tc.failing != "" && strings.Contains(commandLine(c), tc.failing) {
					return fakeAnswer{stderr: "psql: refused\n", status: 1}
				}
				return seedDocker(c)
			})
			if tc.envHeld {
				holdPath(t, to.envDockerFile())
			} else {
				writeFile(t, to.envDockerFile(), "E2E_MODE=docker\n")
			}
			var restoredOn error
			fake := to.exec
			to.exec = runnerFunc(func(ctx context.Context, c command) (int, error) {
				if strings.Contains(commandLine(c), restore) {
					restoredOn = ctx.Err()
				}
				return fake.run(ctx, c)
			})
			interrupted, cancel := context.WithCancel(context.Background())
			cancel()
			p := &provisioning{o: to.orchestrator, cfg: to.testConfig(t)}
			p.seedMigrations(interrupted)

			restored := slices.ContainsFunc(to.runner.lines(), func(l string) bool { return strings.HasSuffix(l, restore) })
			if restored != tc.wantsRestore || restoredOn != nil {
				t.Fatalf("restored = %v on a context that says %v, want %v", restored, restoredOn, tc.wantsRestore)
			}
			if said := strings.Contains(to.out.String(), "WARNING: could not seed a pending migration"); said != tc.wantsRestore {
				t.Fatalf("stdout = %q", to.out)
			}
			if tc.warned != "" {
				assertLines(t, to.errOut.String(), []string{tc.warned, "psql: refused"}, nil)
			}
		})
	}
}

// TestApplyRootSettings_SearchLimits_AreTurnedOff holds the two limits GitLab
// counts searches under to 0, which is how a setting of that kind is turned
// off: GitLab ships thirty searches a minute for a signed-in user, and the
// scenarios that search all sign in as one.
func TestApplyRootSettings_SearchLimits_AreTurnedOff(t *testing.T) {
	var sent url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("the settings sent do not parse as a form: %v", err)
		}
		sent = r.PostForm
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	to := newTestOrchestrator(t, nil)
	p := &provisioning{o: to.orchestrator, cfg: to.testConfig(t), base: server.URL, rootToken: "t"}
	if err := p.applyRootSettings(context.Background()); err != nil {
		t.Fatalf("applyRootSettings = %v", err)
	}
	for _, name := range []string{"search_rate_limit", "search_rate_limit_unauthenticated"} {
		t.Run(name, func(t *testing.T) {
			if got := sent[name]; !slices.Equal(got, []string{"0"}) {
				t.Errorf("%s was sent as %v, want 0 once", name, got)
			}
		})
	}
}

// TestStopPackageMetadataSync_SettingThatDidNotTake_FailsProvisioning holds
// the read-back of the setting: anything but an empty list stops the run.
func TestStopPackageMetadataSync_SettingThatDidNotTake_FailsProvisioning(t *testing.T) {
	stub := &stubInstance{purlTypes: `[1,2]`}
	server := httptest.NewServer(stub)
	defer server.Close()
	to := newTestOrchestrator(t, nil)
	p := &provisioning{o: to.orchestrator, cfg: to.testConfig(t), base: server.URL, rootToken: "t"}
	err := p.stopPackageMetadataSync(context.Background())
	if err == nil || !strings.Contains(err.Error(), "package_metadata_purl_types reads [1,2] after setting it to []") {
		t.Fatalf("stopPackageMetadataSync = %v", err)
	}
}

// TestAuthenticateRoot_PasswordGrantRefused_FallsBackToRails holds an
// instance that refuses the password grant to a root token minted through
// gitlab-rails runner, and one that never answers to the attempts it was
// given.
func TestAuthenticateRoot_PasswordGrantRefused_FallsBackToRails(t *testing.T) {
	server := httptest.NewServer(oauthRefusal{})
	defer server.Close()

	t.Run("rails mints one", func(t *testing.T) {
		to := newTestOrchestrator(t, func(c command) fakeAnswer {
			if strings.Contains(commandLine(c), "gitlab-rails runner") {
				return fakeAnswer{stdout: "E2E_ROOT_TOKEN=glpat-root\n"}
			}
			return fakeAnswer{stdout: "abc\n"}
		})
		cfg := to.testConfig(t)
		cfg.gitlabURL = server.URL
		token, isPAT, err := to.authenticateRoot(context.Background(), cfg, "e2e-root-bootstrap")
		if token != "glpat-root" || !isPAT || err != nil {
			t.Fatalf("authenticateRoot = (%q, %v, %v)", token, isPAT, err)
		}
		if !strings.Contains(to.runner.lines()[1], `name: "e2e-root-bootstrap-#{Time.now.to_i}"`) {
			t.Fatalf("the snippet does not name the token: %q", to.runner.lines()[1])
		}
	})

	t.Run("rails fails too", func(t *testing.T) {
		to := newTestOrchestrator(t, func(c command) fakeAnswer {
			if strings.Contains(commandLine(c), "gitlab-rails runner") {
				return fakeAnswer{stderr: "boom", status: 1}
			}
			return fakeAnswer{}
		})
		to.set("E2E_ROOT_AUTH_ATTEMPTS", "2")
		cfg := to.testConfig(t)
		cfg.gitlabURL = server.URL
		_, _, err := to.authenticateRoot(context.Background(), cfg, "x")
		if err == nil || err.Error() != "failed to authenticate as root after 2 attempts" {
			t.Fatalf("authenticateRoot = %v", err)
		}
		if !strings.Contains(to.out.String(), "Attempt 2/2 failed (HTTP 400, unsupported_grant_type: no password grant), retrying in 10s") {
			t.Fatalf("stdout = %q", to.out.String())
		}
		if !strings.Contains(to.errOut.String(), "Rails bootstrap failed: boom") {
			t.Fatalf("stderr = %q", to.errOut.String())
		}
	})
}

// oauthRefusal is an instance whose OAuth endpoint refuses the password
// grant.
type oauthRefusal struct{}

// ServeHTTP refuses the grant.
func (oauthRefusal) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write([]byte(`{"error":"unsupported_grant_type","error_description":"no password grant"}`))
}
