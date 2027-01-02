// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// provision.go provisions the ephemeral GitLab a run tests: root's token, the
// license of a licensed run, the instance settings the suite needs, the test
// user and its personal access token, and the seeds a scenario cannot create
// through the API. It writes the credentials and the fixture's addresses to
// test/e2e/.env.docker, which every test pass reads.
//
// It is the port of test/e2e/scripts/setup-gitlab.sh, with that script's six
// python3 snippets now encoding/json, encoding/csv, a plain read of the cached
// license and the harness's dotenv reader. The Rails snippets it runs are in
// rails.go.

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The accounts provisioning signs in with and creates. The root password is
// the one the compose file gives GitLab. Both passwords guard only an
// ephemeral instance that listens on this machine and is deleted with its
// volumes when the run ends.
const (
	rootPassword = "E2e_R0ot!xK9mZ#2026" // #nosec G101 -- an ephemeral test instance's password.
	testUser     = "e2e-tester"
	testEmail    = "e2e-tester@example.com"
	testPassword = "E2e_T3st!vQ7nW#2026" // #nosec G101 -- an ephemeral test instance's password.
)

// envDockerDisplay is how the env file is named in what the run prints.
const envDockerDisplay = "test/e2e/.env.docker"

// seedConsumers are the runtime package and surface that each take a private
// copy of a single-use seed. A destructive scenario eats its seed, so the
// three surfaces cannot share one: the individual delete would take the tag
// the meta run still needs, and whichever ran second would have to skip. Both
// seeded scenarios (registry tags, pending approvals) drive Free actions, so
// their tests live in the common package, which runs on every runtime; ce and
// ee gain a slot here when a scenario of theirs starts consuming one. The
// unsuffixed variables are still written beside these.
var seedConsumers = []string{"common:individual", "common:meta", "common:dynamic"}

// seedSlotSuffix is the suffix a consumer slot contributes to a seed
// variable's name, so that common:individual reads back as
// E2E_..._COMMON_INDIVIDUAL. test/e2e/internal/fixture/seeds.go reads it back
// under the same rule.
func seedSlotSuffix(slot string) string {
	return "_" + strings.NewReplacer(":", "_", "-", "_").Replace(strings.ToUpper(slot))
}

// seedSlotInfix is the infix a consumer slot contributes to a seeded object's
// own name, so that common:individual reads back as ...-common-individual-...
func seedSlotInfix(slot string) string {
	return strings.ReplaceAll(slot, ":", "-")
}

// intSetting reads a whole number from the environment, and the fallback when
// it is unset or not a positive number.
func (o *orchestrator) intSetting(key string, fallback int) int {
	value, err := strconv.Atoi(o.get(key))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

// normalizeBool reads a switch the way the provisioning always has: 1, true,
// yes, y and on, in any case, are true, and anything else false.
func normalizeBool(value string) bool {
	switch strings.ToLower(value) {
	case "1", "true", "yes", "y", "on":
		return true
	default:
		return false
	}
}

// provisioning is one attempt at provisioning the instance.
type provisioning struct {
	o         *orchestrator
	cfg       *runConfig
	base      string
	rootToken string
	pat       string
	// licensed says the instance is given a license, and with it the features
	// and seeds only a licensed run reads.
	licensed bool
	envFile  string
}

// provisionGitLab provisions the instance once, and returns why it could not
// when it could not, in which case the caller tries again.
func (o *orchestrator) provisionGitLab(ctx context.Context, cfg *runConfig) error {
	p := &provisioning{
		o: o, cfg: cfg, base: strings.TrimSuffix(cfg.gitlabURL, "/"),
		envFile: o.envDockerFile(),
	}
	fmt.Fprintln(o.stdout, "=== Setting up GitLab E2E test environment ===")
	fmt.Fprintf(o.stdout, "GitLab URL: %s\n", cfg.gitlabURL)

	// 1. Root's token. The readiness probe can go green before the password
	// grant is usable, especially on a fresh container.
	fmt.Fprintln(o.stdout, "  [1/4] Authenticating as root...")
	token, _, authErr := o.authenticateRoot(ctx, cfg, "e2e-root-bootstrap")
	if authErr != nil {
		return authErr
	}
	p.rootToken = token
	fmt.Fprintln(o.stdout, "    Root API token obtained")

	// A run without a license is asked for by name, so GITLAB_ENTERPRISE, which
	// the repository .env of a machine with a license may carry, installs none.
	p.licensed = cfg.runtime == runtimeEE ||
		(cfg.runtime != runtimeEEFree && normalizeBool(o.envOrDotenv("GITLAB_ENTERPRISE")))
	if p.licensed {
		if err := p.activateLicense(ctx); err != nil {
			return err
		}
		if err := p.stopPackageMetadataSync(ctx); err != nil {
			return err
		}
	}
	if err := p.applyRootSettings(ctx); err != nil {
		return err
	}
	if p.licensed {
		p.enableFeatureFlags(ctx)
		p.configureLDAP(ctx)
	}

	userID, userErr := p.ensureTestUser(ctx)
	if userErr != nil {
		return userErr
	}
	if err := p.createToken(ctx, userID); err != nil {
		return err
	}
	p.warmGraphQL(ctx)
	if err := p.writeEnvFile(); err != nil {
		return err
	}
	p.applyUserSettings(ctx)

	if o.dockerAvailable() {
		p.seedRegistry(ctx)
		p.seedMigrations(ctx)
		p.seedPendingUsers(ctx)
		if p.licensed {
			p.seedZoektNode(ctx)
		}
	} else {
		fmt.Fprintln(o.stdout, "  [6/8] docker CLI not found; skipping registry image seeding")
		fmt.Fprintln(o.stdout, "  [7/8] docker CLI not found; skipping db_migration_mark and batched migration seeding")
		fmt.Fprintln(o.stdout, "  [8/8] docker CLI not found; skipping pending-approval user seeding")
	}

	fmt.Fprintln(o.stdout)
	fmt.Fprintln(o.stdout, "=== Setup complete ===")
	fmt.Fprintf(o.stdout, "  User: %s (admin)\n", testUser)
	fmt.Fprintf(o.stdout, "  Token: %s...\n", p.pat[:min(10, len(p.pat))])
	fmt.Fprintf(o.stdout, "  Licensed: %t\n", p.licensed)
	fmt.Fprintf(o.stdout, "  Config: %s\n", envDockerDisplay)
	return nil
}

// authenticateRoot returns a token root can call the API with: an OAuth token
// from the password grant, or, on an instance that refuses that grant, a
// personal access token minted through gitlab-rails runner and named after
// bootstrapName, which it also reports. It asks E2E_ROOT_AUTH_ATTEMPTS times,
// E2E_ROOT_AUTH_INTERVAL seconds apart.
func (o *orchestrator) authenticateRoot(ctx context.Context, cfg *runConfig, bootstrapName string) (token string, isPAT bool, err error) {
	attempts := o.intSetting("E2E_ROOT_AUTH_ATTEMPTS", 30)
	interval := time.Duration(o.intSetting("E2E_ROOT_AUTH_INTERVAL", 10)) * time.Second
	base := strings.TrimSuffix(cfg.gitlabURL, "/")
	lastStatus, lastError := "000", ""
	for attempt := 1; attempt <= attempts; attempt++ {
		answer, askErr := o.do(ctx, apiRequest{
			method: http.MethodPost, url: base + "/oauth/token",
			body:        form("grant_type", "password", "username", "root", "password", rootPassword),
			contentType: formContentType, timeout: 30 * time.Second, retries: 3,
		})
		oauthError := ""
		if askErr == nil {
			lastStatus = statusText(answer, nil)
			if oauth := jsonField(answer.body, "access_token"); oauth != "" {
				return oauth, false, nil
			}
			oauthError = jsonField(answer.body, "error")
			description := jsonField(answer.body, "error_description")
			lastError = oauthError
			if description != "" {
				lastError += ": " + description
			}
		}
		if oauthError == "unsupported_grant_type" {
			fmt.Fprintln(o.stdout, "    Root password grant unsupported; bootstrapping root PAT via GitLab Rails...")
			if pat := o.bootstrapRootToken(ctx, cfg, bootstrapName); pat != "" {
				return pat, true, nil
			}
		}
		detail := lastStatus
		if lastError != "" {
			detail += ", " + lastError
		}
		fmt.Fprintf(o.stdout, "    Attempt %d/%d failed (HTTP %s), retrying in %ds...\n", attempt, attempts, detail, int(interval.Seconds()))
		if waitErr := o.sleep(ctx, interval); waitErr != nil {
			return "", false, waitErr
		}
	}
	return "", false, fmt.Errorf("failed to authenticate as root after %d attempts", attempts)
}

// rootRequest sends one request with root's token.
func (p *provisioning) rootRequest(ctx context.Context, r apiRequest) (apiAnswer, error) {
	r.header = bearer(p.rootToken)
	if r.timeout == 0 {
		r.timeout = 30 * time.Second
	}
	return p.o.do(ctx, r)
}

// licensePlan returns the plan of the license the instance holds, and the
// empty string when it holds none or did not say.
func (p *provisioning) licensePlan(ctx context.Context) string {
	answer, err := p.rootRequest(ctx, apiRequest{url: p.base + "/api/v4/license", retries: 3})
	if err != nil || answer.status != http.StatusOK {
		return ""
	}
	return jsonField(answer.body, "plan")
}

// licenseTimeout is how long an instance is given to report a licensed plan,
// the questions included and not only the pauses between them, and
// licenseInterval how often it is asked. The wait used to be twelve pauses of
// ten seconds and whatever the questions took; an instance that answers each
// with a 502 until it is ready had a little over three minutes of it.
const (
	licenseTimeout  = 4 * time.Minute
	licenseInterval = 10 * time.Second
)

// waitForLicense waits up to licenseTimeout for the instance to report a
// licensed plan.
func (p *provisioning) waitForLicense(ctx context.Context, reason string) bool {
	return p.o.waitUntil(ctx, licenseTimeout, licenseInterval, func(ctx context.Context, elapsed time.Duration) bool {
		if plan := p.licensePlan(ctx); plan != "" {
			fmt.Fprintf(p.o.stdout, "    Enterprise license active (plan: %s)\n", plan)
			return true
		}
		fmt.Fprintf(p.o.stdout, "    Waiting for Enterprise license from %s (%ds of %ds), asked every %ds...\n",
			reason, int(elapsed.Seconds()), int(licenseTimeout.Seconds()), int(licenseInterval.Seconds()))
		return false
	}) == nil
}

// activateLicense makes sure a licensed instance holds its license: it
// installs a legacy key, or checks that the activation code the container
// was started with was applied and caches the license it produced.
func (p *provisioning) activateLicense(ctx context.Context) error {
	license := p.o.resolveEnterpriseLicense(p.cfg.runtime)
	if license == (enterpriseLicense{}) {
		return p.o.missingLicense(p.cfg.runtime)
	}
	if license.key == "" {
		fmt.Fprintln(p.o.stdout, "    Verifying Enterprise activation code applied during installation")
		if !p.waitForLicense(ctx, "activation code") {
			return errors.New("enterprise activation code was not applied. Start the GitLab EE container with GITLAB_ACTIVATION_CODE set, or provide a legacy .gitlab-license key in ENTERPRISE_LICENSE")
		}
		p.cacheCurrentLicense(ctx)
		return nil
	}
	if plan := p.licensePlan(ctx); plan != "" {
		fmt.Fprintf(p.o.stdout, "    Enterprise license already active (plan: %s)\n", plan)
		return nil
	}
	fmt.Fprintf(p.o.stdout, "    Installing Enterprise license from %s\n", license.source)
	answer, err := p.rootRequest(ctx, apiRequest{
		method: http.MethodPost, url: p.base + "/api/v4/license",
		body: form("license", license.key), contentType: formContentType,
		timeout: 60 * time.Second, retries: 3,
	})
	if err != nil || (answer.status != http.StatusOK && answer.status != http.StatusCreated) {
		message := fmt.Sprintf("failed to install Enterprise license (HTTP %s)", statusText(answer, err))
		if len(answer.body) > 0 {
			message += ": " + clip(answer.body, 300)
		}
		return errors.New(message)
	}
	fmt.Fprintln(p.o.stdout, "    Enterprise license installed")
	if !p.waitForLicense(ctx, "license key") {
		return errors.New("enterprise license was installed but could not be verified")
	}
	return nil
}

// cacheCurrentLicense exports the license an activation code produced and
// caches its key, so the next run reuses it. A license it cannot export is
// said so and does not fail the run.
func (p *provisioning) cacheCurrentLicense(ctx context.Context) {
	answer, err := p.rootRequest(ctx, apiRequest{
		url: p.base + "/api/v4/license/usage_export.csv", timeout: 60 * time.Second, retries: 3,
	})
	if err != nil || answer.status != http.StatusOK {
		fmt.Fprintf(p.o.stderr, "WARN: Could not export Enterprise license for reuse (HTTP %s)\n", statusText(answer, err))
		return
	}
	key := licenseKeyFromExport(answer.body)
	if key == "" {
		fmt.Fprintln(p.o.stderr, "WARN: Enterprise license export did not include a reusable license key")
		return
	}
	if cacheErr := p.o.cacheLicense(key); cacheErr != nil {
		fmt.Fprintf(p.o.stderr, "WARN: could not cache the Enterprise license: %v\n", cacheErr)
		return
	}
	fmt.Fprintf(p.o.stdout, "    Enterprise license cached at %s\n", p.o.licenseCacheDisplay())
}

// licenseKeyFromExport reads the license key out of GitLab's usage export,
// a CSV whose row "License Key" carries it in its second field, and returns
// the empty string when it carries none.
func licenseKeyFromExport(export []byte) string {
	reader := csv.NewReader(bytes.NewReader(export))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	for {
		record, err := reader.Read()
		if err != nil {
			return ""
		}
		if len(record) > 1 && record[0] == "License Key" {
			return strings.TrimSpace(record[1])
		}
	}
}

// stopPackageMetadataSync turns off the package metadata sync of a licensed
// instance. The advisories sync ingests GitLab's public advisory feed and
// enqueues a PackageMetadata::GlobalAdvisoryScanWorker in the default queue
// for each advisory: a licensed complete run found 1134 of them among the
// 1342 jobs enqueued, 277 seconds of latency that every scenario waiting on a
// background job paid, until exports, report ingestion and pipelines ran out
// of their waits. No scenario reads synced package metadata, and an empty
// list of purl types is how the setting turns every sync off. The setting is
// read back, because the PUT answers 200 for a parameter the instance
// ignores.
func (p *provisioning) stopPackageMetadataSync(ctx context.Context) error {
	_, _ = p.rootRequest(ctx, apiRequest{
		method: http.MethodPut, url: p.base + "/api/v4/application/settings",
		body: []byte(`{"package_metadata_purl_types":[]}`), contentType: "application/json",
	})
	answer, err := p.rootRequest(ctx, apiRequest{url: p.base + "/api/v4/application/settings"})
	read := "nothing"
	if err == nil && answer.status < http.StatusBadRequest {
		read = purlTypesSetting(answer.body)
	}
	if read == "[]" {
		fmt.Fprintln(p.o.stdout, "    Package metadata sync off (package_metadata_purl_types=[])")
		return nil
	}
	return fmt.Errorf("package_metadata_purl_types reads %s after setting it to [], so the advisory sync would flood Sidekiq", read)
}

// purlTypesSetting returns the package_metadata_purl_types an application
// settings document holds, as JSON with no space in it, so an empty list reads
// the same however the instance wrote it, null when the document leaves it
// out, and nothing when the body is not a JSON object.
func purlTypesSetting(body []byte) string {
	var settings map[string]json.RawMessage
	if json.Unmarshal(body, &settings) != nil {
		return "nothing"
	}
	var value bytes.Buffer
	if json.Compact(&value, settings["package_metadata_purl_types"]) != nil {
		return "null" // A setting the document leaves out is no JSON at all.
	}
	return value.String()
}

// applyRootSettings turns off default branch protection so scenarios can push
// to main, makes deletions final after a day (the minimum) so a permanent
// delete works at once, lets GitLab reach local addresses, turns every rate
// limit off so parallel scenarios never meet a 429, sets the clone root to the
// compose network's name for GitLab, which CI jobs clone through, and turns
// direct transfer on.
func (p *provisioning) applyRootSettings(ctx context.Context) error {
	answer, err := p.rootRequest(ctx, apiRequest{
		method: http.MethodPut, url: p.base + "/api/v4/application/settings",
		body: form(
			"default_branch_protection", "0",
			"deletion_adjourned_period", "1",
			"allow_local_requests_from_web_hooks_and_services", "true",
			"allow_local_requests_from_system_hooks", "true",
			"throttle_authenticated_api_enabled", "false",
			"throttle_authenticated_web_enabled", "false",
			"throttle_unauthenticated_api_enabled", "false",
			"throttle_unauthenticated_web_enabled", "false",
			"throttle_authenticated_packages_api_enabled", "false",
			"throttle_authenticated_git_lfs_enabled", "false",
			"throttle_authenticated_files_api_enabled", "false",
			"throttle_unauthenticated_files_api_enabled", "false",
			"throttle_authenticated_deprecated_api_enabled", "false",
			"throttle_unauthenticated_deprecated_api_enabled", "false",
			// From 19.6, five system hooks a minute for each user.
			"system_hooks_create_limit", "0",
			// Thirty searches a minute for a signed-in user, and every
			// scenario signs in as the same one.
			"search_rate_limit", "0",
			"search_rate_limit_unauthenticated", "0",
			"custom_http_clone_url_root", "http://gitlab-e2e",
			"bulk_import_enabled", "true",
		),
		contentType: formContentType,
	})
	if err != nil || answer.status >= http.StatusBadRequest {
		return fmt.Errorf("the instance settings were refused (HTTP %s)", statusText(answer, err))
	}
	fmt.Fprintln(p.o.stdout, "    Default branch protection disabled, local outbound requests enabled, deletion_adjourned_period=1, rate limiting disabled")
	fmt.Fprintln(p.o.stdout, "    Clone URL root set to http://gitlab-e2e (CI jobs clone via the compose network, not localhost:8929); bulk_import (direct transfer) enabled")
	return nil
}

// enableFeatureFlags turns on the feature flags the licensed scenarios need,
// warning when it cannot.
func (p *provisioning) enableFeatureFlags(ctx context.Context) {
	for _, flags := range []struct{ ruby, label string }{
		{rubyIterationFlags, "iterations"},
		{rubyScanProfileFlags, "security scan profile"},
	} {
		result := p.o.railsRunner(ctx, p.cfg, flags.ruby)
		if result.ok {
			fmt.Fprintf(p.o.stdout, "    %s feature flags enabled\n", capitalize(flags.label))
			continue
		}
		output := result.all
		if output == "" {
			output = "unknown"
		}
		fmt.Fprintf(p.o.stderr, "    WARN: could not enable %s feature flags (output: %s)\n", flags.label, output)
	}
}

// capitalize upper-cases the first letter of a label.
func capitalize(label string) string {
	if label == "" {
		return label
	}
	return strings.ToUpper(label[:1]) + label[1:]
}

// configureLDAP points the licensed instance's LDAP integration at the
// e2e-ldap container when compose has one. GitLab honors LDAP only once the
// integration exists, so it is created when GitLab has none, and a refusal is
// a warning rather than a silent miss, since the group LDAP scenarios would
// otherwise run against an integration nobody configured. Without the
// container those scenarios take their error path.
func (p *provisioning) configureLDAP(ctx context.Context) {
	if !p.o.succeeds(ctx, command{name: "docker", args: append(append([]string{}, p.cfg.compose...), "ps", "-q", "e2e-ldap")}) {
		return
	}
	url := p.base + "/api/v4/ldap/ldapmain"
	answer, err := p.rootRequest(ctx, apiRequest{url: url, retries: 5})
	switch {
	case err == nil && answer.status == http.StatusOK:
		fmt.Fprintln(p.o.stdout, "    LDAP integration 'ldapmain' already configured")
		return
	case err != nil || answer.status != http.StatusNotFound:
		fmt.Fprintf(p.o.stderr, "    WARN: could not query LDAP (HTTP %s, body: %s)\n", statusText(answer, err), orUnknown(answer.body))
		return
	}
	// The bind password follows the compose file's E2E_LDAP_ADMIN_PASSWORD,
	// so a compose override keeps the two in step.
	answer, err = p.rootRequest(ctx, apiRequest{
		method: http.MethodPut, url: url,
		body: form(
			"host", "ldap-e2e",
			"port", "389",
			"uid", "uid",
			"bind_dn", "cn=admin,dc=example,dc=com",
			"password", p.o.getOr("E2E_LDAP_ADMIN_PASSWORD", "ldapadmin"),
			"encryption", "no",
			"verify_certificates", "false",
			"active_directory", "false",
			"block_auto_created_users", "false",
		),
		contentType: formContentType, retries: 3,
	})
	if err == nil && answer.status >= 200 && answer.status < 300 {
		fmt.Fprintln(p.o.stdout, "    LDAP integration 'ldapmain' configured against e2e-ldap")
		return
	}
	fmt.Fprintf(p.o.stderr, "    WARN: PUT %s returned HTTP %s, body: %s\n", url, statusText(answer, err), orUnknown(answer.body))
}

// orUnknown writes a body for a warning, or unknown when there is none.
func orUnknown(body []byte) string {
	if len(body) == 0 {
		return "unknown"
	}
	return string(body)
}

// ensureTestUser creates the admin test user, or finds the one an earlier
// provisioning of the same instance created, and returns its id.
func (p *provisioning) ensureTestUser(ctx context.Context) (string, error) {
	fmt.Fprintf(p.o.stdout, "  [2/4] Creating test user '%s'...\n", testUser)
	for attempt := 1; attempt <= 6; attempt++ {
		answer, err := p.rootRequest(ctx, apiRequest{
			method: http.MethodPost, url: p.base + "/api/v4/users",
			body: form(
				"email", testEmail,
				"username", testUser,
				"name", "E2E Test User",
				"password", testPassword,
				"skip_confirmation", "true",
				"admin", "true",
			),
			contentType: formContentType, retries: 3,
		})
		if id := jsonField(answer.body, "id"); err == nil && id != "" {
			fmt.Fprintf(p.o.stdout, "    User created (ID: %s)\n", id)
			return id, nil
		}
		answer, err = p.rootRequest(ctx, apiRequest{url: p.base + "/api/v4/users?username=" + testUser, retries: 3})
		if id := jsonFirstField(answer.body, "id"); err == nil && id != "" {
			fmt.Fprintf(p.o.stdout, "    User already exists (ID: %s)\n", id)
			return id, nil
		}
		fmt.Fprintf(p.o.stdout, "    Attempt %d/6: user not available yet, retrying in 3s...\n", attempt)
		if waitErr := p.o.sleep(ctx, 3*time.Second); waitErr != nil {
			return "", waitErr
		}
	}
	return "", errors.New("failed to create or find test user after 6 attempts")
}

// createToken creates the test user's personal access token.
//
// admin_mode is among its scopes because the server narrows its own catalog
// to the scopes the token reports at startup, and without it the five admin
// groups internal/tools/scope_filter.go lists are withheld; a suite that
// drives the real binary would then be served a smaller surface than the one
// it means to cover. The user is an admin, so GitLab accepts the scope.
func (p *provisioning) createToken(ctx context.Context, userID string) error {
	fmt.Fprintln(p.o.stdout, "  [3/4] Creating Personal Access Token...")
	for attempt := 1; attempt <= 3; attempt++ {
		answer, err := p.rootRequest(ctx, apiRequest{
			method: http.MethodPost, url: p.base + "/api/v4/users/" + userID + "/personal_access_tokens",
			body: form(
				"name", "e2e-token",
				"scopes[]", "api",
				"scopes[]", "read_user",
				"scopes[]", "read_repository",
				"scopes[]", "write_repository",
				"scopes[]", "admin_mode",
			),
			contentType: formContentType, retries: 3,
		})
		if token := jsonField(answer.body, "token"); err == nil && token != "" {
			p.pat = token
			fmt.Fprintln(p.o.stdout, "    PAT created successfully")
			return nil
		}
		fmt.Fprintf(p.o.stdout, "    Attempt %d/3 failed, retrying in 3s...\n", attempt)
		if waitErr := p.o.sleep(ctx, 3*time.Second); waitErr != nil {
			return waitErr
		}
	}
	return errors.New("failed to create Personal Access Token after 3 attempts")
}

// warmGraphQL asks the GraphQL endpoint three times, so the first work items
// query of the suite does not meet a cold Puma worker under a tight deadline.
func (p *provisioning) warmGraphQL(ctx context.Context) {
	fmt.Fprintln(p.o.stdout, "  [3.5/4] Warming up GraphQL endpoint...")
	for range 3 {
		_, _ = p.o.do(ctx, apiRequest{
			method: http.MethodPost, url: p.base + "/api/graphql",
			header: bearer(p.pat), contentType: "application/json",
			body:    []byte(`{"query":"{ currentUser { id username } }"}`),
			timeout: 30 * time.Second,
		})
	}
}

// writeEnvFile writes test/e2e/.env.docker afresh with the run's credentials
// and the fixture's addresses inside the compose network, for its owner alone
// whatever mode the one an earlier run left has.
func (p *provisioning) writeEnvFile() error {
	fmt.Fprintf(p.o.stdout, "  [4/8] Writing %s...\n", envDockerDisplay)
	lines := []string{
		"GITLAB_URL=" + p.cfg.gitlabURL,
		"GITLAB_TOKEN=" + p.pat,
		"GITLAB_MCP_SKIP_TLS_VERIFY=true",
		"GITLAB_ENTERPRISE=" + strconv.FormatBool(p.licensed),
		"E2E_MODE=docker",
		"E2E_FIXTURE_URL=http://e2e-fixture:8080",
		"E2E_GITLAB_INTERNAL_URL=http://gitlab-e2e",
		"E2E_ROOT_TOKEN=" + p.rootToken,
	}
	return writePrivateFile(p.envFile, strings.Join(lines, "\n")+"\n")
}

// appendEnv adds lines to the env file provisioning wrote, warning when it
// cannot. It replaces the file with a longer one rather than writing to its
// end, so an append that fails leaves the file as it was: a line of it that
// stayed would name a seed the caller, told of the failure, takes back.
func (o *orchestrator) appendEnv(lines ...string) bool {
	path := o.envDockerFile()
	content, err := os.ReadFile(path) // #nosec G304 -- the run's own env file.
	if err == nil {
		err = writePrivateFile(path, string(content)+strings.Join(lines, "\n")+"\n")
	}
	if err != nil {
		fmt.Fprintf(o.stderr, "WARN: could not write %s: %v\n", envDockerDisplay, err)
		return false
	}
	return true
}

// applyUserSettings turns on the external importer sources, which GitLab
// ships disabled and the importer scenarios need before credentials even
// matter, and turns off default branch protection for new projects again,
// with the test user's token: GitLab applies that protection after a project
// is created, so a scenario that unprotects and pushes at once raced it.
func (p *provisioning) applyUserSettings(ctx context.Context) {
	fmt.Fprintln(p.o.stdout, "  [5/8] Applying instance settings (importer sources, no default branch protection)...")
	answer, err := p.o.do(ctx, apiRequest{
		method: http.MethodPut, url: p.base + "/api/v4/application/settings",
		header: privateToken(p.pat), contentType: formContentType,
		body:    []byte("import_sources[]=github&import_sources[]=bitbucket&import_sources[]=bitbucket_server&default_branch_protection=0"),
		timeout: 30 * time.Second,
	})
	if err != nil || answer.status >= http.StatusBadRequest {
		fmt.Fprintln(p.o.stdout, "      WARNING: instance settings update rejected; importer and branch-protection coverage may misbehave")
	}
}

// seedRegistry pushes two tags into one registry project per seed consumer,
// so the registry repository and tag scenarios exercise real repositories
// instead of skipping: deleting a tag, or the repository, is itself a
// scenario, so a shared project would leave the second surface without the
// tag it asserts on. It is best effort, and a seed it cannot push leaves its
// scenario to skip.
//
// docker login is avoided on purpose: on macOS the credential helper needs an
// unlocked keychain, which a non-interactive session does not have. A scratch
// DOCKER_CONFIG with the credential written into config.json sidesteps the
// helper, and links to the user's contexts and CLI plugins keep the active
// context and buildx working from it.
func (p *provisioning) seedRegistry(ctx context.Context) {
	host := p.o.getOr("REGISTRY_HOST", "localhost:5050")
	fmt.Fprintf(p.o.stdout, "  [6/8] Seeding container registry images (%s)...\n", host)
	config, err := os.MkdirTemp("", "e2e-docker-config")
	if err != nil {
		fmt.Fprintf(p.o.stdout, "      WARNING: could not make a Docker configuration for the seeding (%v); registry tag e2e coverage will skip\n", err)
		return
	}
	defer os.RemoveAll(config)
	auth := base64.StdEncoding.EncodeToString([]byte(testUser + ":" + p.pat))
	content := fmt.Sprintf(`{"auths":{%q:{"auth":%q}}}`, host, auth)
	if err = os.WriteFile(filepath.Join(config, "config.json"), []byte(content), 0o600); err != nil {
		fmt.Fprintf(p.o.stdout, "      WARNING: could not write the seeding's Docker configuration (%v); registry tag e2e coverage will skip\n", err)
		return
	}
	for _, sub := range []string{"contexts", "cli-plugins"} {
		if info, statErr := os.Stat(filepath.Join(p.o.homeDir, ".docker", sub)); statErr == nil && info.IsDir() {
			_ = os.Symlink(filepath.Join(p.o.homeDir, ".docker", sub), filepath.Join(config, sub))
		}
	}
	docker := func(args ...string) bool {
		env := environOf(withVar(p.o.vars, "DOCKER_CONFIG", config))
		return p.o.succeeds(ctx, command{name: "docker", args: args, env: env, stderr: p.o.stderr})
	}
	if !docker("pull", "busybox:stable") {
		fmt.Fprintln(p.o.stdout, "      WARNING: could not pull busybox:stable; registry tag e2e coverage will skip")
		return
	}
	seed := func(project, variable string) {
		answer, _ := p.o.do(ctx, apiRequest{
			method: http.MethodPost, url: p.base + "/api/v4/projects",
			header: privateToken(p.pat), contentType: formContentType,
			body:    form("name", project, "visibility", "private"),
			timeout: 30 * time.Second,
		})
		path := jsonField(answer.body, "path_with_namespace")
		if path == "" {
			// The project may already exist from an earlier provisioning.
			path = testUser + "/" + project
		}
		image := host + "/" + path
		if docker("tag", "busybox:stable", image+":seed-a") && docker("tag", "busybox:stable", image+":seed-b") &&
			docker("push", image+":seed-a") && docker("push", image+":seed-b") && p.o.appendEnv(variable+"="+path) {
			fmt.Fprintf(p.o.stdout, "      Seeded %s with tags seed-a, seed-b (%s)\n", image, variable)
			return
		}
		fmt.Fprintf(p.o.stdout, "      WARNING: registry image seeding failed for %s; %s coverage will skip\n", path, variable)
	}
	const project = "e2e-registry-seed"
	seed(project, "E2E_REGISTRY_PROJECT")
	for _, slot := range seedConsumers {
		seed(project+"-"+seedSlotInfix(slot), "E2E_REGISTRY_PROJECT"+seedSlotSuffix(slot))
	}
}

// seedMigrations seeds the two database states the admin migration routes
// need: a pending schema migration, for the db_migration_mark happy path,
// and a finished batched background migration, for the routes that name one
// by its id.
//
// A healthy instance has no stuck migration to mark, so the newest executed
// post_migrate row is deleted from schema_migrations, which makes Rails
// consider that migration pending, and its version is exported; the scenario
// marks it, which puts the row back, so the instance ends the run as it
// started. This is the one seed that cannot be given a copy per consumer: an
// instance has a single schema_migrations table and a single newest version,
// so its scenario runs on one surface, which the test declares.
func (p *provisioning) seedMigrations(ctx context.Context) {
	fmt.Fprintln(p.o.stdout, "  [7/8] Seeding a pending schema migration for db_migration_mark coverage...")
	version := strings.Join(strings.Fields(p.o.railsRunner(ctx, p.cfg, rubyNewestPostMigration).stdout), "")
	if numericVersion.MatchString(version) && p.seedPendingMigration(ctx, version) {
		fmt.Fprintf(p.o.stdout, "      Removed schema_migrations row %s; the mark test restores it\n", version)
	} else {
		fmt.Fprintln(p.o.stdout, "      WARNING: could not seed a pending migration; db_migration_mark happy path will skip")
	}

	fmt.Fprintln(p.o.stdout, "      Seeding a finished batched background migration for the by-ID routes...")
	id := printedValue(p.o.railsRunner(ctx, p.cfg, rubyFinishedBatchedMigration).stdout, "E2E_BATCHED_MIGRATION_ID", digits)
	if id != "" && p.o.appendEnv("E2E_BATCHED_MIGRATION_ID="+id) {
		fmt.Fprintf(p.o.stdout, "      Batched background migration %s is finished; its pause and resume answer 422\n", id)
	} else {
		fmt.Fprintln(p.o.stdout, "      WARNING: could not seed a batched background migration; its by-ID scenario will skip")
	}
}

// restoreTimeout bounds the statement that puts a deleted migration row back.
const restoreTimeout = time.Minute

// seedPendingMigration deletes one migration's row and exports its version,
// and reports whether it did both. The scenario puts the row back, so when it
// will never learn the version the row is put back here: a stack kept after
// the run would otherwise hold a migration that looks pending for good. It is
// put back after a delete that failed as well, since one cut short may have
// been committed, and on a context the run's end does not cancel.
func (p *provisioning) seedPendingMigration(ctx context.Context, version string) bool {
	if p.o.composeExec(ctx, p.cfg, "gitlab-psql", "-c", fmt.Sprintf(sqlDeleteMigration, version)).ok &&
		p.o.appendEnv("E2E_DB_MIGRATION_VERSION="+version) {
		return true
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restoreTimeout)
	defer cancel()
	if result := p.o.composeExec(ctx, p.cfg, "gitlab-psql", "-c", fmt.Sprintf(sqlRestoreMigration, version)); !result.ok {
		fmt.Fprintf(p.o.stderr, "WARN: could not put schema_migrations row %s back, so this instance may report that migration as pending (output: %s)\n",
			version, orUnknown([]byte(result.all)))
	}
	return false
}

// seedPendingUsers seeds users pending approval, so the approve and reject
// happy paths can run: an admin-created user is born active, and the
// require-admin-approval setting only affects self-signups, which have no
// API, so the users are created through the API and their state flipped
// through Rails, exactly the state a real pending signup has. Approving
// re-activates one and rejecting deletes the other, so nothing lingers. Each
// consumer slot gets a pair of its own, since each scenario consumes its
// user, and the unsuffixed pair is written beside them.
func (p *provisioning) seedPendingUsers(ctx context.Context) {
	fmt.Fprintln(p.o.stdout, "  [8/8] Seeding pending-approval users for approve/reject coverage...")
	suffix := strconv.FormatInt(p.o.now().Unix(), 10)
	var ids, lines []string
	pair := func(label, infix, variableSuffix string) {
		approve := p.createPendingUser(ctx, "e2e-pending-approve-"+infix+suffix, "approve")
		reject := p.createPendingUser(ctx, "e2e-pending-reject-"+infix+suffix, "reject")
		if approve == "" || reject == "" {
			fmt.Fprintf(p.o.stdout, "      WARNING: could not create the %s pending pair; its approve/reject happy path will skip\n", label)
			return
		}
		ids = append(ids, approve, reject)
		lines = append(lines,
			"E2E_PENDING_APPROVE_USER_ID"+variableSuffix+"="+approve,
			"E2E_PENDING_REJECT_USER_ID"+variableSuffix+"="+reject)
		fmt.Fprintf(p.o.stdout, "      Users %s (approve) and %s (reject) seeded for %s\n", approve, reject, label)
	}
	pair("the frozen suite", "", "")
	for _, slot := range seedConsumers {
		pair(slot, seedSlotInfix(slot)+"-", seedSlotSuffix(slot))
	}
	if len(ids) == 0 {
		return
	}
	list := strings.Join(ids, ",")
	if p.o.railsRunner(ctx, p.cfg, fmt.Sprintf(rubyPendingApproval, list)).ok && p.o.appendEnv(lines...) {
		fmt.Fprintf(p.o.stdout, "      Users %s set to blocked_pending_approval\n", list)
	} else {
		fmt.Fprintln(p.o.stdout, "      WARNING: could not flip user states to pending approval; approve/reject happy paths will skip")
	}
}

// createPendingUser creates one throwaway user for a pending-approval seed
// and returns its numeric id, or the empty string when GitLab did not create
// it. The id is interpolated into Ruby, so anything but digits is refused.
// The password is random: the account is only ever approved or rejected, and
// nothing signs in with it.
func (p *provisioning) createPendingUser(ctx context.Context, username, role string) string {
	answer, err := p.o.do(ctx, apiRequest{
		method: http.MethodPost, url: p.base + "/api/v4/users",
		header: privateToken(p.pat), contentType: formContentType,
		body: form(
			"username", username,
			"email", username+"@e2e-test.local",
			"name", "E2E Pending "+role,
			"password", "E2eP!"+p.o.randomHex(8),
			"skip_confirmation", "true",
		),
		timeout: 30 * time.Second,
	})
	id := jsonField(answer.body, "id")
	if err != nil || !digits.MatchString(id) {
		return ""
	}
	return id
}

// seedZoektNode registers one offline Zoekt node on a licensed instance, so
// the Zoekt routes that name a node have one to name. A Docker instance runs
// no Zoekt, and the only route that registers a node is internal and needs
// the GitLab Shell secret, so the node is written through Rails.
func (p *provisioning) seedZoektNode(ctx context.Context) {
	fmt.Fprintln(p.o.stdout, "  [8.5/8] Seeding an offline Zoekt node for the routes that name a node...")
	id := printedValue(p.o.railsRunner(ctx, p.cfg, rubyOfflineZoektNode).stdout, "E2E_ZOEKT_NODE_ID", digits)
	if id != "" && p.o.appendEnv("E2E_ZOEKT_NODE_ID="+id) {
		fmt.Fprintf(p.o.stdout, "      Zoekt node %s is registered and offline\n", id)
		return
	}
	fmt.Fprintln(p.o.stdout, "      WARNING: could not seed a Zoekt node; the scenario on a seeded node will skip")
}
