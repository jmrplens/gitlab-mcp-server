// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// rails.go holds what the provisioning runs inside the GitLab container: the
// gitlab-rails runner snippets, which stay Ruby since Ruby is what runs there,
// and the one database statement. Each is handed to the container as one
// argument, so nothing here is evaluated by a shell.
//
// The provisioning cannot reach these states through the API: a root token
// where the password grant is refused, a feature flag, a stuck migration, a
// finished batched migration, a user pending approval and an offline Zoekt
// node have no route that creates them.

package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
)

// rubyRootToken mints a personal access token for root, for an instance that
// refuses the password grant. %s is what the token is named after.
const rubyRootToken = `
require "securerandom"

user = User.find_by_username!("root")
token_value = "glpat-#{SecureRandom.hex(24)}"
token = user.personal_access_tokens.create!(
  name: "%s-#{Time.now.to_i}",
  scopes: ["api"],
  expires_at: Date.today + 1
)
token.set_token(token_value)
token.save!
puts "E2E_ROOT_TOKEN=#{token_value}"
`

// rubyIterationFlags turns on the iterations feature flags, without which the
// iterations API answers 403 even with an Ultimate license and a token that
// may read them.
const rubyIterationFlags = "Feature.enable(:iterations); Feature.enable(:iteration_license); puts 'OK'"

// rubyScanProfileFlags turns on the security scan profile flags. They are on
// by default from GitLab 19.0, but the dependency scanning default profile's
// attach path is guarded by the second, so both are turned on to keep the
// scan profile scenarios deterministic across image bumps.
const rubyScanProfileFlags = "Feature.enable(:security_scan_profiles_feature); Feature.enable(:security_scan_profiles_dependency_scanning); puts 'OK'"

// rubyNewestPostMigration prints the newest post_migrate migration's version.
//
// The version must be one the web process can resolve to a migration file.
// Omnibus configures the migration paths as ["db/migrate",
// "/opt/.../db/post_migrate"]: the first is relative, and Puma runs with its
// working directory at / (verified on gitlab-ce 19.3), so the API resolves
// only the post_migrate directory. A db/migrate version therefore answers 404
// on POST /admin/migrations/:v/mark even though gitlab-rails runner, whose
// working directory is the Rails root, sees it. The newest post_migrate
// migration both resolve, and it is recent enough never to be a squashed row.
const rubyNewestPostMigration = "puts ActiveRecord::Base.connection_pool.migration_context.migrations.select { |m| m.filename.include?('/post_migrate/') }.last.version"

// rubyFinishedBatchedMigration writes one finished batched background
// migration. The scheduler never runs a finished one, so the job class it
// names need not exist, and GitLab answers its pause and resume with the 422
// that proves each request reached its route and changes nothing, which lets
// every surface share the one row. find_or_initialize_by keeps a rerun on the
// same instance to that row.
const rubyFinishedBatchedMigration = `
migration = Gitlab::Database::BackgroundMigration::BatchedMigration.find_or_initialize_by(
  job_class_name: "E2eSeededBatchedMigration", table_name: "projects", column_name: "id", gitlab_schema: "gitlab_main")
migration.assign_attributes(min_value: 1, max_value: 1, batch_size: 1, sub_batch_size: 1, interval: 120) if migration.new_record?
migration.save!
migration.update_columns(status: 3, finished_at: Time.current)
puts "E2E_BATCHED_MIGRATION_ID=#{migration.id}"
`

// rubyPendingApproval puts users in the state a pending signup has. %s is a
// list of numeric ids, which is all that is ever interpolated into it.
const rubyPendingApproval = "User.where(id: [%s]).update_all(state: 'blocked_pending_approval')"

// rubyOfflineZoektNode registers one Zoekt node that GitLab counts offline.
// Its last_seen_at is in the year 2000: Zoekt assigns work only to online
// nodes, and marks a node lost only while another node is online, so nothing
// ever schedules work on this one or deletes it. Its URLs end in .invalid, a
// domain that never resolves. A fixed UUID keeps a rerun to the one row.
const rubyOfflineZoektNode = `
node = Search::Zoekt::Node.find_or_initialize_by(uuid: "e2e00000-0000-4000-8000-00000000e2e0")
node.assign_attributes(index_base_url: "http://zoekt-e2e.invalid", search_base_url: "http://zoekt-e2e.invalid",
  last_seen_at: Time.utc(2000, 1, 1), metadata: { "name" => "e2e-offline-node" })
node.save!
puts "E2E_ZOEKT_NODE_ID=#{node.id}"
`

// sqlDeleteMigration removes one schema_migrations row, which makes Rails
// consider that migration pending. %s is the version the runner printed,
// digits alone.
const sqlDeleteMigration = "DELETE FROM schema_migrations WHERE version='%s'"

// sqlRestoreMigration puts that row back, and changes nothing when it is
// there, so it can follow a delete nobody knows the outcome of.
const sqlRestoreMigration = "INSERT INTO schema_migrations (version) VALUES ('%s') ON CONFLICT DO NOTHING"

// numericVersion is what a migration version may be before it is put into
// SQL.
var numericVersion = regexp.MustCompile(`^\d+$`)

// execResult is what a command run in the gitlab service wrote: its standard
// output alone, which is where a snippet prints the value it was run for,
// and everything it wrote, which is what a warning quotes.
type execResult struct {
	stdout, all string
	ok          bool
}

// sharedOutput collects what a program writes to both of its streams, in the
// order it arrives. exec copies two streams that are not one writer on a
// goroutine each, so the builder they meet in is locked.
type sharedOutput struct {
	mu   sync.Mutex
	text strings.Builder
}

// Write adds what one stream was sent.
func (s *sharedOutput) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text.Write(p)
}

// String is everything both streams were sent.
func (s *sharedOutput) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text.String()
}

// composeExec runs a command in the gitlab service and returns what it wrote
// and whether it exited 0.
func (o *orchestrator) composeExec(ctx context.Context, cfg *runConfig, args ...string) execResult {
	full := append(append(append([]string{}, cfg.compose...), "exec", "-T", "gitlab"), args...)
	var stdout strings.Builder
	var all sharedOutput
	status, err := o.exec.run(ctx, command{
		name: "docker", args: full, env: o.environ(),
		stdout: io.MultiWriter(&stdout, &all), stderr: &all,
	})
	return execResult{stdout: stdout.String(), all: all.String(), ok: err == nil && status == 0}
}

// railsRunner runs one Ruby snippet with gitlab-rails runner in the gitlab
// service.
func (o *orchestrator) railsRunner(ctx context.Context, cfg *runConfig, ruby string) execResult {
	return o.composeExec(ctx, cfg, "gitlab-rails", "runner", ruby)
}

// printedValue returns the last value a snippet printed as KEY=value whose
// value matches the pattern, and the empty string when it printed none.
func printedValue(output, key string, value *regexp.Regexp) string {
	found := ""
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		if v, ok := strings.CutPrefix(scanner.Text(), key+"="); ok && value.MatchString(v) {
			found = v
		}
	}
	return found
}

// anyValue and digits are the two shapes a printed value is held to.
var (
	anyValue = regexp.MustCompile(`^.+$`)
	digits   = numericVersion
)

// dockerAvailable reports whether a docker CLI is on PATH, which every step
// that reaches into the stack needs.
func (o *orchestrator) dockerAvailable() bool {
	_, err := o.lookPath("docker")
	return err == nil
}

// gitlabServiceRunning reports whether compose can name the gitlab service,
// which a Rails snippet needs.
func (o *orchestrator) gitlabServiceRunning(ctx context.Context, cfg *runConfig) bool {
	return o.dockerAvailable() && o.succeeds(ctx, command{name: "docker", args: append(append([]string{}, cfg.compose...), "ps", "-q", "gitlab")})
}

// bootstrapRootToken mints a root token through gitlab-rails runner, for an
// instance that refuses the password grant, and returns it, or the empty
// string with the reason said when it could not.
func (o *orchestrator) bootstrapRootToken(ctx context.Context, cfg *runConfig, name string) string {
	if !o.gitlabServiceRunning(ctx, cfg) {
		return ""
	}
	result := o.railsRunner(ctx, cfg, fmt.Sprintf(rubyRootToken, name))
	if !result.ok {
		fmt.Fprintf(o.stderr, "    Rails bootstrap failed: %s\n", clip([]byte(result.all), 300))
		return ""
	}
	return printedValue(result.stdout, "E2E_ROOT_TOKEN", anyValue)
}
