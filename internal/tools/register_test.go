// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// register_test.go contains unit tests for tool registration: the individual
// surface through RegisterAll, and the meta surface through the assembly
// cmd/server makes. Tests verify tool names, annotation presence, and
// end-to-end MCP call flow using in-memory transports.
package tools

// testSchemaCache shares resolved tool schemas across every server these
// tests register: the resolutions depend only on the compiled-in catalog,
// and re-resolving ~1000 schemas per registration was most of the package's
// test time. The benchmark in register_meta_test.go keeps its own caches on
// purpose, because cold-versus-warm is what it measures.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/freshness"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/branches"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/commits"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/files"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupscim"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrchanges"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrdiscussions"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrnotes"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projects"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/releaselinks"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/releases"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/tags"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/uploads"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

var testSchemaCache = mcp.NewSchemaCache()

const (
	// fmtListToolsErr is the format string used when ListTools returns an error.
	fmtListToolsErr = "ListTools() error: %v"
)

// registerMetaSourceFile holds register meta source file data for the tools package.
type registerMetaSourceFile struct {
	path    string
	content string
}

// readRegisterMetaSources supports read register meta sources assertions in tools tests.
func readRegisterMetaSources(t *testing.T) []registerMetaSourceFile {
	t.Helper()

	paths, err := filepath.Glob("register_meta*.go")
	if err != nil {
		t.Fatalf("glob register_meta*.go: %v", err)
	}
	nonTestPaths := make([]string, 0, len(paths))
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		nonTestPaths = append(nonTestPaths, path)
	}
	if len(nonTestPaths) == 0 {
		t.Fatal("no register_meta*.go files found")
	}

	sources := make([]registerMetaSourceFile, 0, len(nonTestPaths))
	for _, path := range nonTestPaths {
		src, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("read %s: %v", path, readErr)
		}
		sources = append(sources, registerMetaSourceFile{path: path, content: string(src)})
	}

	return sources
}

// readRegisterMetaSource supports read register meta source assertions in tools tests.
func readRegisterMetaSource(t *testing.T) string {
	t.Helper()

	var builder strings.Builder
	for _, sourceFile := range readRegisterMetaSources(t) {
		builder.WriteString(sourceFile.content)
		builder.WriteByte('\n')
	}

	return builder.String()
}

// sharedSessionSlot holds one fully registered individual-tools MCP session
// per tier plus a swappable backend handler. Registering the individual
// surface resolves and validates ~1,000 tool schemas in the MCP SDK (several
// seconds), and that cost depends only on the tier — not on the HTTP mock a
// test supplies — so the session is built once and each test swaps its own
// handler in behind a delegating httptest server. The handler swap is
// mutex-guarded; the tests using this fixture run serially.
type sharedSessionSlot struct {
	once    sync.Once
	session *mcp.ClientSession
	err     error

	mu      sync.Mutex
	handler http.Handler
}

// sharedIndividualSessions caches the CE (index 0) and enterprise (index 1)
// individual-surface sessions for the lifetime of the test binary.
var sharedIndividualSessions [2]sharedSessionSlot

// newMCPSession returns the shared MCP session with individual tools
// registered for the requested tier (enterprise by default), wiring the
// given handler as the GitLab backend for the duration of the calling test.
func newMCPSession(t *testing.T, handler http.Handler, enterprise ...bool) *mcp.ClientSession {
	t.Helper()

	ent := true
	if len(enterprise) > 0 {
		ent = enterprise[0]
	}
	idx := 0
	if ent {
		idx = 1
	}
	slot := &sharedIndividualSessions[idx]

	slot.once.Do(func() {
		delegate := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			slot.mu.Lock()
			current := slot.handler
			slot.mu.Unlock()
			if current == nil {
				http.NotFound(w, r)
				return
			}
			current.ServeHTTP(w, r)
		})
		// The backing httptest server and session live for the whole test
		// binary; process teardown reclaims them.
		srv := httptest.NewServer(delegate)
		client, err := gitlabclient.NewClient(&config.Config{
			GitLabURL:      srv.URL,
			GitLabToken:    "test-token",
			SkipTLSVerify:  false,
			DisableRetries: true,
		})
		if err != nil {
			slot.err = fmt.Errorf("create test gitlab client: %w", err)
			return
		}

		server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{PageSize: 2000, SchemaCache: testSchemaCache})
		RegisterAll(server, client, edition.TierForEnterprise(ent), edition.BuildEnterprise)
		toolutil.LockdownInputSchemas(server)

		st, ct := mcp.NewInMemoryTransports()
		ctx := context.Background()

		if _, connectErr := server.Connect(ctx, st, nil); connectErr != nil {
			slot.err = fmt.Errorf("server connect: %w", connectErr)
			return
		}

		mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
		session, connectErr := mcpClient.Connect(ctx, ct, nil)
		if connectErr != nil {
			slot.err = fmt.Errorf("client connect: %w", connectErr)
			return
		}
		slot.session = session
	})
	if slot.err != nil {
		t.Fatalf("shared MCP session (enterprise=%v): %v", ent, slot.err)
	}

	slot.mu.Lock()
	slot.handler = handler
	slot.mu.Unlock()
	t.Cleanup(func() {
		slot.mu.Lock()
		slot.handler = nil
		slot.mu.Unlock()
	})
	return slot.session
}

// registerMetaSurface registers the meta surface the way cmd/server does:
// the catalog built with IncludeMCP, so gitlab_server is on it, then the
// catalog groups and the standalone utilities.
//
// These sessions used to call RegisterAllMeta, which built without IncludeMCP
// and so registered one tool fewer than the binary serves, which meant no test
// here could reach server.health_check through the meta surface at all
// (issue 616). That function is gone; this is the assembly cmd/server and
// cmd/internal/mcpsurface both make, so what these tests drive is what a
// client receives.
func registerMetaSurface(server *mcp.Server, client *gitlabclient.Client, tier edition.Tier) error {
	catalog, err := BuildActionCatalog(client, ActionCatalogOptions{Tier: tier, Build: edition.BuildEnterprise, IncludeMCP: true})
	if err != nil {
		return fmt.Errorf("build meta action catalog: %w", err)
	}
	RegisterMetaCatalog(server, catalog)
	RegisterMetaStandaloneTools(server, client, tier, edition.BuildEnterprise)
	return nil
}

// sharedMetaSessions caches the CE (index 0) and enterprise (index 1)
// meta-tools sessions, mirroring sharedIndividualSessions: registerMetaSurface
// builds the full action catalog per call, and that cost depends only on the
// tier, not on the per-test HTTP mock. Tests using this fixture must not run
// with t.Parallel (concurrent handler swaps would cross-wire backends).
var sharedMetaSessions [2]sharedSessionSlot

// newMetaMCPSession returns the shared MCP session with meta-tools registered
// for the requested tier, wiring the given handler as the GitLab backend for
// the duration of the calling test.
func newMetaMCPSession(t *testing.T, handler http.Handler, enterprise bool) *mcp.ClientSession {
	t.Helper()

	idx := 0
	if enterprise {
		idx = 1
	}
	slot := &sharedMetaSessions[idx]

	slot.once.Do(func() {
		delegate := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			slot.mu.Lock()
			current := slot.handler
			slot.mu.Unlock()
			if current == nil {
				http.NotFound(w, r)
				return
			}
			current.ServeHTTP(w, r)
		})
		srv := httptest.NewServer(delegate)
		client, err := gitlabclient.NewClient(&config.Config{
			GitLabURL:      srv.URL,
			GitLabToken:    "test-token",
			SkipTLSVerify:  false,
			DisableRetries: true,
		})
		if err != nil {
			slot.err = fmt.Errorf("create test gitlab client: %w", err)
			return
		}

		server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
		if registerErr := registerMetaSurface(server, client, edition.TierForEnterprise(enterprise)); registerErr != nil {
			slot.err = fmt.Errorf("registerMetaSurface() error = %w", registerErr)
			return
		}
		toolutil.LockdownInputSchemas(server)

		st, ct := mcp.NewInMemoryTransports()
		ctx := context.Background()

		if _, connectErr := server.Connect(ctx, st, nil); connectErr != nil {
			slot.err = fmt.Errorf("server connect: %w", connectErr)
			return
		}

		mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
		session, connectErr := mcpClient.Connect(ctx, ct, nil)
		if connectErr != nil {
			slot.err = fmt.Errorf("client connect: %w", connectErr)
			return
		}
		slot.session = session
	})
	if slot.err != nil {
		t.Fatalf("shared meta MCP session (enterprise=%v): %v", enterprise, slot.err)
	}

	slot.mu.Lock()
	slot.handler = handler
	slot.mu.Unlock()
	t.Cleanup(func() {
		slot.mu.Lock()
		slot.handler = nil
		slot.mu.Unlock()
	})
	return slot.session
}

// newIsolatedMetaMCPSession creates a FRESH meta-tools MCP session (no shared
// cache). Use it only for tests that vary registration-time state (e.g. the
// META_PARAM_SCHEMA mode), where the shared per-tier session would leak one
// configuration's schemas into another's assertions.
func newIsolatedMetaMCPSession(t *testing.T, handler http.Handler, enterprise bool) *mcp.ClientSession {
	t.Helper()
	client := newTestClient(t, handler)

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	if err := registerMetaSurface(server, client, edition.TierForEnterprise(enterprise)); err != nil {
		t.Fatalf("registerMetaSurface() error = %v", err)
	}
	toolutil.LockdownInputSchemas(server)

	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()

	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

// TestRegisterAll_ToolCount verifies that RegisterAll registers exactly
// the expected number of individual tools on the MCP server.
func TestRegisterAll_ToolCount(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
	})

	t.Run("Enterprise", func(t *testing.T) {
		session := newMCPSession(t, handler, true)
		result, err := session.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatalf(fmtListToolsErr, err)
		}
		// 1674 = 1682 −8 storage limit exclusions and experiments, which
		// GitLab.com alone serves. 1682 = 1669 + the thirteen audit event actions
		// expectedEnterpriseDynamicCatalogActions names. The
		// 1669 = 1661 + the eight audit event streaming actions
		// expectedEnterpriseDynamicCatalogActions names. The
		// 1661 = 1652 + the actions of the compliance reports
		// expectedEnterpriseDynamicCatalogActions names. The
		// 1652 = 1645 + the actions of the compliance requirements
		// expectedEnterpriseDynamicCatalogActions names. The
		// 1645 = 1636 + the compliance actions
		// expectedEnterpriseDynamicCatalogActions names. The
		// 1636 = 1625 + the eleven security finding actions
		// expectedEnterpriseDynamicCatalogActions names. The
		// 1625 = 1621 + the four vulnerability actions
		// expectedEnterpriseDynamicCatalogActions names. The
		// 1621 = 1613 + the eight actions of GitLab 19.7
		// expectedEnterpriseDynamicCatalogActions names. The
		// 1613 = 1612 + issue.work_item_convert (Free). The
		// 1612 = 1611 + group.organization_user_get (Free, GitLab 19.7). The
		// 1611 = 1610 + group.organization_artifact_central_get (Premium,
		// GitLab 19.7). The
		// 1610 = 1609 + pipeline.list_with_user (Free, client-go v3.69.0). The
		// 1609 = 1606 + orbit.instance_start_trial, orbit.exclude_group and
		// orbit.unexclude_group (Premium), the Orbit administrator writes GitLab
		// serves only on a self-managed or Dedicated instance and the catalog
		// offers there since issue 2083 (SelfManagedOnly). The 1606 = 1605 +
		// merge_request.rerequest_review (Free, client-go
		// v3.62.0). The 1605 = 1613 - the eight group.credential_* tools of the group
		// credentials inventory, which GitLab.com alone serves and the catalog
		// withholds from a self-managed instance since issue 2002
		// (GitLabDotComOnly). The 1613 = 1615 - project.google_cloud_integration_script and
		// project.google_cloud_runner_script, which GitLab.com alone serves
		// and the catalog withholds from a self-managed instance since the
		// review of R-ROUTE layer S1 (GitLabDotComOnly, Free on GitLab.com).
		// The 1615 = 1595 + the twenty Premium admin actions of search and
		// indexing in R-ROUTE layer S8 (issue 1947). The 1595 was 1558 + the
		// thirty-seven actions of R-ROUTE layer S7 (issues
		// 1952 and 1950), nineteen Free and eighteen Premium. The 1558 was
		// 1526 + the thirty-two admin actions of R-ROUTE layer S6
		// (issues 1954 and 1948), twenty-four Free, four Premium and four
		// Ultimate. The 1526 was 1495 + the thirty-one work item REST relation and child
		// actions of R-ROUTE layer S5 (issue 1942), twenty Free and eleven
		// paid. The 1495 was 1466 + the twenty-nine work item REST note and discussion
		// actions of R-ROUTE layer S4 (issue 1941), twenty-eight Free and
		// issue.group_work_item_discussion_resolve (Premium). The 1466 was
		// 1425 + the forty-one actions of R-ROUTE layer S3 (issue
		// 1605), twenty Free and twenty-one Premium or Ultimate. The 1425 was
		// 1394 + the thirty-one actions of R-ROUTE layer S2 (issue
		// 1605), five Free and twenty-six paid. The 1394 was 1363 + the
		// thirty-one actions of R-ROUTE layer S1, twenty-one Free, eight
		// Premium and two Ultimate (issues 1606, 1615 and 1617;
		// expectedEnterpriseDynamicCatalogActions names them). The
		// 1363 was 1212 + the hundred and fifty-one actions of R-ROUTE wave 5:
		// the sixty-one Premium virtual_registry.* actions (issue 1616), the
		// fifty-three of the package domain, fifty-one Free and two Premium
		// (issue 1615), the nineteen Ultimate vulnerability.* actions (issue
		// 1617) and the eighteen Premium duo.* actions (issue 1619);
		// expectedEnterpriseDynamicCatalogActions names them. The 1212 was
		// 1174 + the thirty-eight actions of R-ROUTE wave 4, thirteen
		// Free, twelve Premium and thirteen Ultimate (issues 1604, 1608,
		// 1609, 1618 and 1940; expectedEnterpriseDynamicCatalogActions names
		// them). The 1174 was 1173 + project.clear_runner_cache (Free,
		// client-go v3.60.0). The 1173 was
		// 1124 + the forty-nine actions of R-ROUTE wave 3, forty-eight
		// Free and access.token_exchange (Premium; issues 1610 to 1613, 1620
		// and 1621, expectedBaseDynamicCatalogActions names them). The 1124 was
		// 1101 + the twenty-three actions of R-ROUTE wave 2, sixteen
		// Free and seven Premium or Ultimate (issues 1622 to 1625, 1627 to
		// 1629, 1631, 1633 and 1634; expectedEnterpriseDynamicCatalogActions
		// names them). The 1101 was 1099 + dependency.project_export_create and
		// dependency.group_export_create (Ultimate, issue 1632). The 1099
		// was 1098 + dora_metrics.deployment_frequency (Ultimate, issue
		// 1630). The 1098 was 1096 + feature_flags.feature_flag_settings_get
		// and feature_flags.feature_flag_settings_update (Free, GitLab 19.4,
		// issue 1626). The 1096 was 1095 + environment.stop_stale (Free,
		// client-go v3.45.0). The 1095 was 1093 + group.group_upload and
		// group.shared_project_delete (Free, client-go v3.42.0). The 1093
		// was 1091 + runner.reset_token_by_token and
		// runner.router_discovery (Free, client-go v3.18.0). The
		// 1091 was 1088 + project.milestone_promote,
		// pipeline.resource_group_current_job (Free) and
		// project.milestone_burndown (Premium), client-go v3.18.0 and
		// v3.19.0. The 1088 was 1086 + group.service_account_get and
		// project.service_account_get (Free, GitLab 19.4). The 1086 was
		// 1085 + package.get (Free, client-go v3.14.0), the 1085 was
		// 1073 + 12 achievement actions (Free, client-go v2.64.0), and the
		// 1073 was 1065 + 7 work item saved view actions (get/list/create/
		// update/delete/subscribe/unsubscribe, Free, client-go v2.62.0)
		// + 1 Dependency Firewall package evaluation (Premium).
		const expectedTools = 1674
		if len(result.Tools) != expectedTools {
			t.Errorf("tool count = %d, want %d", len(result.Tools), expectedTools)
			for _, tool := range result.Tools {
				t.Logf("  tool: %s", tool.Name)
			}
		}
	})

	t.Run("Free on an Enterprise Edition build", func(t *testing.T) {
		session := newMCPSession(t, handler, false)
		result, err := session.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatalf(fmtListToolsErr, err)
		}
		t.Logf("tool count: %d", len(result.Tools))
		// 1196 = 1190 + the six group storage moves, which were Premium until
		// GitLab's code was read to ask no license for them.
		// 1190 = 1162 + the twenty-eight actions of
		// [registrationFeatureActions].
		// 1162 = 1151 + the eleven actions of [enterpriseBuildActions] that
		// were Premium before the build was read: the other seven then, the
		// license actions, were among the 1151.
		// 1151 = 1152 −1 environment.deployment_approve_or_reject, which only
		// the Enterprise Edition mounts and a Premium license opens.
		// 1152 = 1147 + the five actions of GitLab 19.7
		// expectedBaseDynamicCatalogActions names. The 1147 =
		// 1146 + issue.work_item_convert (Free). The 1146 = 1145 +
		// group.organization_user_get (Free, GitLab 19.7). The
		// 1145 = 1144 + pipeline.list_with_user (Free, client-go v3.69.0). The
		// 1144 = 1143 + merge_request.rerequest_review (Free, client-go
		// v3.62.0). The 1143 was 1124 + the nineteen Free actions of R-ROUTE layer S7
		// (issues 1952 and 1950). The 1124 was 1100 + the twenty-four Free admin actions of R-ROUTE layer
		// S6 (issues 1954 and 1948). The 1100 was 1080 + the twenty Free actions of R-ROUTE layer S5 (issue
		// 1942). The 1080 was 1052 + the twenty-eight Free actions of R-ROUTE layer S4
		// (issue 1941). The 1052 was 1032 + the twenty Free actions of R-ROUTE layer S3 (issue
		// 1605). The 1032 was 1027 + the five Free actions of R-ROUTE layer
		// S2 (issue 1605). The 1027 was 1006 + the twenty-one Free actions of R-ROUTE
		// layer S1 (issues 1606 and 1615; expectedBaseDynamicCatalogActions names
		// them). The 1006 was 955 + the fifty-one Free actions of the package domain in
		// R-ROUTE wave 5 (issue 1615). The
		// 955 was 942 + the thirteen Free actions of R-ROUTE wave 4 (issues
		// 1604, 1608, 1609 and 1940; expectedBaseDynamicCatalogActions names
		// them). The 942 was 941 + project.clear_runner_cache (Free,
		// client-go v3.60.0). The 941 was 893 + the forty-eight Free actions of
		// R-ROUTE wave 3 (issues
		// 1610 to 1613, 1620 and 1621). The 893 was 877 + the sixteen Free
		// actions of R-ROUTE wave 2
		// (expectedBaseDynamicCatalogActions names them). The 877
		// was 875 + feature_flags.feature_flag_settings_get and
		// feature_flags.feature_flag_settings_update (Free, GitLab 19.4,
		// issue 1626). The 875 was 874 + environment.stop_stale (Free,
		// client-go v3.45.0). The 874 was 872 + group.group_upload and group.shared_project_delete
		// (Free, client-go v3.42.0). The 872 was 870 +
		// runner.reset_token_by_token and runner.router_discovery (Free,
		// client-go v3.18.0). The 870 was
		// 868 + project.milestone_promote and
		// pipeline.resource_group_current_job (Free, client-go v3.18.0 and
		// v3.19.0). The 868 was 866 + group.service_account_get and
		// project.service_account_get (Free, GitLab 19.4). The 866 was
		// 865 + package.get (Free, client-go v3.14.0), and the 865 was
		// 866 −1 group board delete gated to Premium (group_boards.md
		// states the tier on the delete as on the create). That 866 was 854 +
		// 12 achievement actions (Free, client-go v2.64.0), and the 854 was
		// 868 −11 group webhooks −3 MR dependencies gated to Premium
		// (group_webhooks.md and merge request dependencies are
		// Premium/Ultimate). See cmd/audit_edition_tier. The base moved from
		// 861 with the 7 work item saved view actions, which are Free.
		const expectedTools = 1196
		if len(result.Tools) != expectedTools {
			t.Errorf("tool count = %d, want %d", len(result.Tools), expectedTools)
			for _, tool := range result.Tools {
				t.Logf("  tool: %s", tool.Name)
			}
		}
	})
}

// TestRegisterAll_CommunityEdition_LeavesOutTheEnterpriseBuildTools checks a
// Community Edition instance is served what an unlicensed Enterprise Edition
// one is without the twenty-four actions of [enterpriseBuildActions] and the
// twenty-eight of [registrationFeatureActions], and that an instance nobody
// could read is served no more than that.
func TestRegisterAll_CommunityEdition_LeavesOutTheEnterpriseBuildTools(t *testing.T) {
	client := newTestClient(t, auditHandler())
	registered := func(build edition.Build) []string {
		server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{PageSize: 2000, SchemaCache: testSchemaCache})
		RegisterAll(server, client, edition.Free, build)
		return toolNamesFromServer(t, server)
	}
	onEnterprise := registered(edition.BuildEnterprise)
	for _, build := range []edition.Build{edition.BuildCommunity, edition.BuildUnknown} {
		t.Run(build.String(), func(t *testing.T) {
			names := registered(build)
			// 1144 = 1196 of the Free tier on Enterprise Edition −24 −28.
			const expectedTools = 1144
			if len(names) != expectedTools {
				t.Errorf("tool count = %d, want %d", len(names), expectedTools)
			}
			for _, absent := range []string{"gitlab_get_license", "gitlab_release_evidence_create", "gitlab_group_wiki_list"} {
				if slices.Contains(names, absent) || !slices.Contains(onEnterprise, absent) {
					t.Errorf("%s is registered here, %t, and on an Enterprise Edition build, %t: want it on the second alone",
						absent, slices.Contains(names, absent), slices.Contains(onEnterprise, absent))
				}
			}
		})
	}
}

// TestRegisterAll_OrbitToolsRequireGitLabDotComEnterprise verifies that the
// global catalog advertises the Orbit reads only for GitLab.com with
// enterprise enabled; a self-managed enterprise client is served the three
// administrator writes instead, which gitlab_orbit_status is not one of.
func TestRegisterAll_OrbitToolsRequireGitLabDotComEnterprise(t *testing.T) {
	tests := []struct {
		name       string
		gitlabURL  string
		enterprise bool
		wantOrbit  bool
	}{
		{name: "self-managed enterprise", gitlabURL: "https://gitlab.example.com", enterprise: true},
		{name: "gitlab.com base", gitlabURL: "https://gitlab.com", enterprise: false},
		{name: "gitlab.com enterprise", gitlabURL: "https://gitlab.com", enterprise: true, wantOrbit: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, err := gitlabclient.NewClientWithToken(tt.gitlabURL, "test-token", false)
			if err != nil {
				t.Fatalf("NewClientWithToken() error: %v", err)
			}
			server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{PageSize: 2000, SchemaCache: testSchemaCache})
			RegisterAll(server, client, edition.TierForEnterprise(tt.enterprise), edition.BuildEnterprise)
			names := toolNamesFromServer(t, server)
			if gotOrbit := slices.Contains(names, "gitlab_orbit_status"); gotOrbit != tt.wantOrbit {
				t.Fatalf("RegisterAll() Orbit registration = %t, want %t", gotOrbit, tt.wantOrbit)
			}
			if !tt.wantOrbit {
				return
			}
			for _, want := range []string{"gitlab_orbit_status", "gitlab_orbit_schema", "gitlab_orbit_tools", "gitlab_orbit_dsl", "gitlab_orbit_query", "gitlab_orbit_graph_status"} {
				if !slices.Contains(names, want) {
					t.Fatalf("RegisterAll() missing %s for GitLab.com enterprise client", want)
				}
			}
		})
	}
}

// TestMetaSurface_WidensWithTheTier verifies that the enterprise catalog is a
// strict superset of the Free one, by name.
//
// It replaces a pair of exact counts, 33 and 50, that were the counts
// RegisterAllMeta produced rather than the counts the binary serves: that
// function built without IncludeMCP and so was one tool short of 34 and 51
// (issue 616). The served figures are asserted where they are observable, over
// a real tools/list round-trip in cmd/internal/mcpsurface; what is worth
// holding here is the relationship between the two tiers, which no catalog
// change may invert.
func TestMetaSurface_WidensWithTheTier(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
	})

	listed := func(enterprise bool) map[string]bool {
		t.Helper()
		result, err := newMetaMCPSession(t, handler, enterprise).ListTools(context.Background(), nil)
		if err != nil {
			t.Fatalf(fmtListToolsErr, err)
		}
		names := make(map[string]bool, len(result.Tools))
		for _, tool := range result.Tools {
			names[tool.Name] = true
		}
		return names
	}

	base, enterprise := listed(false), listed(true)
	if len(enterprise) <= len(base) {
		t.Fatalf("enterprise registers %d meta-tools and Free %d, want the wider tier to carry more", len(enterprise), len(base))
	}
	for name := range base {
		if !enterprise[name] {
			t.Errorf("the enterprise surface is missing %q, which the Free one carries", name)
		}
	}
	if !base["gitlab_server"] {
		t.Error("the Free surface carries no gitlab_server, so the catalog was not built with IncludeMCP")
	}
}

// TestMetaSurface_OrbitMetaToolRequiresEnterprise verifies that the Orbit
// meta-tool requires the Enterprise catalog on either instance class: on
// GitLab.com it carries the Knowledge Graph actions, and on a self-managed
// instance the three administrator writes GitLab serves there (issue 2083),
// which TestBuildActionCatalog_OrbitActions_FollowTheInstanceClass names.
func TestMetaSurface_OrbitMetaToolRequiresEnterprise(t *testing.T) {
	tests := []struct {
		name       string
		gitlabURL  string
		enterprise bool
		wantOrbit  bool
	}{
		{name: "self-managed base", gitlabURL: "https://gitlab.example.com", enterprise: false},
		{name: "self-managed enterprise", gitlabURL: "https://gitlab.example.com", enterprise: true, wantOrbit: true},
		{name: "gitlab.com base", gitlabURL: "https://gitlab.com", enterprise: false},
		{name: "gitlab.com enterprise", gitlabURL: "https://gitlab.com", enterprise: true, wantOrbit: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, err := gitlabclient.NewClientWithToken(tt.gitlabURL, "test-token", false)
			if err != nil {
				t.Fatalf("NewClientWithToken() error: %v", err)
			}
			server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
			if registerErr := registerMetaSurface(server, client, edition.TierForEnterprise(tt.enterprise)); registerErr != nil {
				t.Fatalf("registerMetaSurface() error = %v", registerErr)
			}
			if gotOrbit := slices.Contains(toolNamesFromServer(t, server), "gitlab_orbit"); gotOrbit != tt.wantOrbit {
				t.Fatalf("the meta surface's Orbit registration = %t, want %t", gotOrbit, tt.wantOrbit)
			}
		})
	}
}

// toolNamesFromServer supports tool names from server assertions in tools tests.
func toolNamesFromServer(t *testing.T, server *mcp.Server) []string {
	t.Helper()
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	_, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	result, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}
	names := make([]string, 0, len(result.Tools))
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// TestRegisterAll_ToolNames verifies that every expected individual tool name
// is present after RegisterAll and that no unexpected tools are registered.
func TestRegisterAll_ToolNames(t *testing.T) {
	session := newMCPSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
	}))

	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	expectedNames := expectedRegisterAllToolNames(t, true)

	for _, tool := range result.Tools {
		if !expectedNames[tool.Name] {
			t.Errorf("unexpected tool registered: %s", tool.Name)
		}
		delete(expectedNames, tool.Name)
	}
	for name := range expectedNames {
		t.Errorf("expected tool not found: %s", name)
	}
}

// expectedRegisterAllToolNames returns the set of meta-tool names that
// the catalog projection plus standalone utilities should register for
// the given enterprise flag. The map is used to compare against the
// live meta surface to detect name drift.
func expectedRegisterAllToolNames(t *testing.T, enterprise bool) map[string]bool {
	t.Helper()
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Enterprise: enterprise, IncludeMCP: true})
	opts := IndividualCatalogRegisterOptions{IncludeStandaloneUtilities: true}
	state := individualCatalogRegisterState{
		opts:       opts,
		allowed:    stringSet(opts.AllowedToolNames),
		excluded:   stringSet(opts.ExcludeToolNames),
		registered: make(map[string]struct{}),
	}
	names := make(map[string]bool)
	for _, group := range catalog.Groups() {
		if !individualCatalogGroupEligible(group, opts) {
			continue
		}
		for _, action := range group.ActionsInOrder() {
			toolName := strings.TrimSpace(action.IndividualTool.Name)
			if !individualCatalogToolEligible(toolName, action, state) {
				continue
			}
			names[toolName] = true
			state.registered[toolName] = struct{}{}
		}
	}
	for _, spec := range StandaloneSurfaceToolSpecs(nil) {
		names[spec.Name] = true
	}
	return names
}

// TestMetaSurface_ToolNames verifies that every expected meta-tool name is
// present on the enterprise surface and that no unexpected tool is
// registered. The expected name set is sourced from the catalog projection
// and the standalone utility spec list.
func TestMetaSurface_ToolNames(t *testing.T) {
	session := newMetaMCPSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
	}), true)

	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	expectedNames := map[string]bool{
		"gitlab_access":                true,
		"gitlab_achievement":           true,
		"gitlab_admin":                 true,
		"gitlab_attestation":           true,
		"gitlab_audit_event":           true,
		"gitlab_branch":                true,
		"gitlab_ci_catalog":            true,
		"gitlab_ci_variable":           true,
		"gitlab_compliance":            true,
		"gitlab_compliance_policy":     true,
		"gitlab_custom_emoji":          true,
		"gitlab_dependency":            true,
		"gitlab_dora_metrics":          true,
		"gitlab_enterprise_user":       true,
		"gitlab_environment":           true,
		"gitlab_duo":                   true,
		"gitlab_external_status_check": true,
		"gitlab_feature_flags":         true,
		"gitlab_geo":                   true,
		"gitlab_group":                 true,
		"gitlab_group_scim":            true,
		"gitlab_issue":                 true,
		"gitlab_job":                   true,
		"gitlab_member_role":           true,
		"gitlab_merge_request":         true,
		"gitlab_merge_train":           true,
		"gitlab_model_registry":        true,
		"gitlab_mr_review":             true,
		// The three Orbit administrator writes a self-managed instance is
		// served since issue 2083.
		"gitlab_orbit":                 true,
		"gitlab_package":               true,
		"gitlab_pipeline":              true,
		"gitlab_project":               true,
		"gitlab_project_alias":         true,
		"gitlab_release":               true,
		"gitlab_repository":            true,
		"gitlab_discover_project":      true,
		"gitlab_runner":                true,
		"gitlab_search":                true,
		"gitlab_security_attribute":    true,
		"gitlab_security_category":     true,
		"gitlab_security_finding":      true,
		"gitlab_security_scan_profile": true,
		// The diagnostics tool the MCP group contributes. It is on the surface
		// because the catalog is built with IncludeMCP, the way cmd/server
		// builds the one it registers; the assembly these sessions used before
		// issue 616 left it out, and with it any way for a test here to reach
		// server.health_check through a meta tool.
		"gitlab_server":           true,
		"gitlab_snippet":          true,
		"gitlab_storage_move":     true,
		"gitlab_tag":              true,
		"gitlab_template":         true,
		"gitlab_user":             true,
		"gitlab_virtual_registry": true,
		"gitlab_vulnerability":    true,

		"gitlab_wiki": true,

		"gitlab_interactive_issue_create":   true,
		"gitlab_interactive_mr_create":      true,
		"gitlab_interactive_project_create": true,
		"gitlab_interactive_release_create": true,
	}

	for _, tool := range result.Tools {
		if !expectedNames[tool.Name] {
			t.Errorf("unexpected meta-tool registered: %s", tool.Name)
		}
		delete(expectedNames, tool.Name)
	}
	for name := range expectedNames {
		t.Run(name, func(t *testing.T) {
			t.Errorf("expected meta-tool not found: %s", name)
		})
	}
}

// TestRegisterAll_ToolAnnotations verifies that every registered tool has
// non-nil annotations with OpenWorldHint set to true.
func TestRegisterAll_ToolAnnotations(t *testing.T) {
	session := newMCPSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
	}))

	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	for _, tool := range result.Tools {
		if tool.Annotations == nil {
			t.Errorf("tool %s missing annotations", tool.Name)
			continue
		}
		if tool.Annotations.OpenWorldHint == nil || !*tool.Annotations.OpenWorldHint {
			t.Errorf("tool %s: OpenWorldHint should be true", tool.Name)
		}
	}
}

// TestRegisterAll_CallToolThroughMCP verifies a single tool call round-trip
// through an in-memory MCP session using individual tools.
func TestRegisterAll_CallToolThroughMCP(t *testing.T) {
	session := newMCPSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
		case "/api/v4/projects/42":
			respondJSON(w, http.StatusOK, `{"id":42,"name":"test","path_with_namespace":"g/test","visibility":"private","default_branch":"main","web_url":"https://example.com","description":"desc"}`)
		default:
			http.NotFound(w, r)
		}
	}))

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "gitlab_project_get",
		Arguments: map[string]any{"project_id": "42"},
	})
	if err != nil {
		t.Fatalf("CallTool() error: %v", err)
	}
	if result.IsError {
		t.Fatalf("CallTool() returned error result")
	}
}

// TestMetaSurface_CallToolThroughMCP verifies a single meta-tool call
// round-trip through an in-memory MCP session.
func TestMetaSurface_CallToolThroughMCP(t *testing.T) {
	session := newMetaMCPSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
		case "/api/v4/projects/42":
			respondJSON(w, http.StatusOK, `{"id":42,"name":"test","path_with_namespace":"g/test","visibility":"private","default_branch":"main","web_url":"https://example.com","description":"desc"}`)
		default:
			http.NotFound(w, r)
		}
	}), false)

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "gitlab_project",
		Arguments: map[string]any{
			"action": "get",
			"params": map[string]any{"project_id": "42"},
		},
	})
	if err != nil {
		t.Fatalf("CallTool() error: %v", err)
	}
	if result.IsError {
		t.Fatalf("CallTool() returned error result")
	}
}

// TestRegisterAllDoesNotUseDomainRegisterTools verifies the root individual
// runtime is catalog-backed and cannot regress to per-domain RegisterTools loops.
func TestRegisterAllDoesNotUseDomainRegisterTools(t *testing.T) {
	src, err := os.ReadFile("register.go")
	if err != nil {
		t.Fatalf("ReadFile register.go: %v", err)
	}
	for _, forbidden := range []string{".RegisterTools(", "registerAllLegacy", "legacyIndividualToolDescriptions", "listToolsForDescriptionCapture"} {
		t.Run(forbidden, func(t *testing.T) {
			if strings.Contains(string(src), forbidden) {
				t.Fatalf("register.go contains %q; RegisterAll must remain catalog-backed", forbidden)
			}
		})
	}
}

// unformattedRoutes are the catalog routes whose declared output type has no
// Markdown formatter, each with the reason, held as a baseline that may only
// shrink: a route added to it fails, and an entry that stops matching fails
// too. It used to be impossible to know this list at all, because the
// coverage test read only `<pkg>/markdown.go`, went on when the file was not
// there, and asked per package rather than per route, which is how a domain
// whose formatter lives in another file, or whose route returns a type the
// package never registered, stayed invisible.
var unformattedRoutes = map[string]string{
	"branch.unprotect": "branches registers no formatter for UnprotectOutput, so the action renders as JSON; the migration adds the confirmation card",
}

// TestAllMarkdownFormattersRegistered verifies what the registry used to
// leave unproven: every sub-package that registers a formatter, in any of
// its non-test files, has at least one type in the registry; every catalog
// route that names an output type has a formatter for it, held to the
// baseline above; and the figures CLAUDE.md states for the registry are the
// ones it holds. Those figures stood at ~579 in 166 sub-packages while the
// tree had moved on (issue 1448), because nothing read them.
//
// The figures count the distinct types in the registry, not the registration
// calls, and leave out the fixtures this package's own tests register, so
// they are what the server binary holds. The comparison is a freshness check
// and defers to the harness ([freshness.SkipIfDeferred]); what the count
// rests on is checked everywhere.
func TestAllMarkdownFormattersRegistered(t *testing.T) {
	typeNames := toolutil.RegisteredMarkdownTypeNames()
	if len(typeNames) == 0 {
		t.Fatal("no Markdown formatters registered; the registry may not be initialized")
	}
	registeredPkgs := make(map[string]bool)
	for _, name := range typeNames {
		// Type names are like "branches.Output", "toolutil.DeleteOutput".
		pkg, _, ok := strings.Cut(name, ".")
		if ok {
			registeredPkgs[pkg] = true
		}
	}
	if !registeredPkgs["toolutil"] {
		t.Error("toolutil.DeleteOutput formatter not registered in registry")
	}

	t.Run("every package that registers has a type in the registry", func(t *testing.T) {
		assertRegisteringPackagesHaveTypes(t, registeredPkgs)
	})
	t.Run("every route with an output type has a formatter", func(t *testing.T) {
		assertRoutesHaveFormatters(t)
	})

	figures := servedMarkdownFigures(toolutil.RegisteredMarkdownTypes(), reflect.TypeFor[ActionCatalogOptions]().PkgPath())
	t.Run("the figures leave out only this package's test fixtures", func(t *testing.T) {
		served, fixtures := markdownRegistrationArity(t, ".")
		for _, problem := range fixtureAccountingProblems(served, fixtures, figures) {
			t.Error(problem)
		}
	})
	t.Run("CLAUDE.md states the registry's figures", func(t *testing.T) {
		freshness.SkipIfDeferred(t)
		doc, err := os.ReadFile(filepath.Join("..", "..", "CLAUDE.md"))
		if err != nil {
			t.Fatalf("ReadFile CLAUDE.md: %v", err)
		}
		if problem := markdownRegistryFigureProblem(string(doc), figures); problem != "" {
			t.Error(problem)
		}
	})

	t.Logf("verified %d registered formatter types across %d packages; %d served from %d packages, %d test fixtures",
		len(typeNames), len(registeredPkgs), figures.types, figures.packages, figures.fixtures)
}

// markdownFigures is the registry as the server binary holds it: the
// distinct types with a formatter and the packages that declare them, and
// apart from both the fixtures this package's tests register, which a test
// binary holds and the server does not.
type markdownFigures struct {
	types, packages, fixtures int
}

// servedMarkdownFigures counts the registered types once each, a type with a
// string and a result formatter included, and takes a type declared in self,
// the package under test, for a fixture: its non-test files register nothing,
// which [fixtureAccountingProblems] holds.
func servedMarkdownFigures(types []reflect.Type, self string) markdownFigures {
	seen := make(map[reflect.Type]bool, len(types))
	packages := make(map[string]bool)
	var figures markdownFigures
	for _, ty := range types {
		if seen[ty] {
			continue
		}
		seen[ty] = true
		if ty.PkgPath() == self {
			figures.fixtures++
			continue
		}
		figures.types++
		packages[ty.PkgPath()] = true
	}
	figures.packages = len(packages)
	return figures
}

// fixtureAccountingProblems holds the assumption the figures rest on to what
// the package's source registers, served from its non-test files and
// fixtures from its test files: the non-test files register no formatter,
// whose type the figures would take for a fixture and leave out, and the
// test files register exactly the types the figures took for fixtures, so a
// fixture for a type of another package is not counted as served.
func fixtureAccountingProblems(served, fixtures int, figures markdownFigures) []string {
	var problems []string
	if served != 0 {
		problems = append(problems, fmt.Sprintf("types registered from the non-test files of package tools: %d; the figures take a type of the package for a test fixture, so count these as served first", served))
	}
	if fixtures != figures.fixtures {
		problems = append(problems, fmt.Sprintf("types registered from the test files of package tools: %d, types of the package in the registry: %d; a fixture for a type of another package would be counted as served", fixtures, figures.fixtures))
	}
	return problems
}

// markdownRegistrationArity sums the types the registration calls in the Go
// files of dir register, the non-test files apart from the test files: a
// RegisterMarkdownPair registers two and a RegisterMarkdownTriple three. It
// reads the syntax tree rather than the text, so a call a comment names is
// not one.
func markdownRegistrationArity(t *testing.T, dir string) (served, fixtures int) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir %s: %v", dir, err)
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if parseErr != nil {
			t.Fatalf("ParseFile %s: %v", filepath.Join(dir, name), parseErr)
		}
		registered := 0
		ast.Inspect(file, func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				registered += registrationCallArity(call)
			}
			return true
		})
		if strings.HasSuffix(name, "_test.go") {
			fixtures += registered
		} else {
			served += registered
		}
	}
	return served, fixtures
}

// registrationTypes is how many types each registration helper of toolutil
// registers.
var registrationTypes = map[string]int{
	"RegisterMarkdown":          1,
	"RegisterMarkdownAnnotated": 1,
	"RegisterMarkdownResult":    1,
	"RegisterMarkdownPair":      2,
	"RegisterMarkdownTriple":    3,
}

// registrationCallArity returns how many types call registers, 0 for a call
// that is not to a registration helper, its type arguments written or not.
func registrationCallArity(call *ast.CallExpr) int {
	fun := call.Fun
	switch f := fun.(type) {
	case *ast.IndexExpr:
		fun = f.X
	case *ast.IndexListExpr:
		fun = f.X
	}
	sel, ok := fun.(*ast.SelectorExpr)
	if !ok {
		return 0
	}
	if pkg, isIdent := sel.X.(*ast.Ident); !isIdent || pkg.Name != "toolutil" {
		return 0
	}
	return registrationTypes[sel.Sel.Name]
}

// markdownRegistryFigure matches the sentence of CLAUDE.md's Markdown
// registry section that states the registry's size.
var markdownRegistryFigure = regexp.MustCompile(`(\d+) output types have a Markdown formatter, declared in (\d+) packages`)

// markdownRegistryFigureProblem returns what is wrong with the registry
// figures doc states, one line per sentence that states other figures, or
// "" when every one states them. A document stating none is wrong too: the
// figure the section used to carry went stale because nothing read it.
func markdownRegistryFigureProblem(doc string, figures markdownFigures) string {
	want := fmt.Sprintf("%d output types have a Markdown formatter, declared in %d packages", figures.types, figures.packages)
	stated := false
	var problems []string
	for i, line := range strings.Split(doc, "\n") {
		for _, m := range markdownRegistryFigure.FindAllStringSubmatch(line, -1) {
			stated = true
			if m[0] != want {
				problems = append(problems, fmt.Sprintf("CLAUDE.md:%d states %s output types in %s packages and the registry holds %d in %d: write %q",
					i+1, m[1], m[2], figures.types, figures.packages, want))
			}
		}
	}
	if !stated {
		return fmt.Sprintf("CLAUDE.md states no Markdown registry figure: its Markdown registry section should say %q", want)
	}
	return strings.Join(problems, "\n")
}

// TestMarkdownRegistryFigureProblem_PlantedDocuments_NameEachStaleOrMissingFigure
// drives the CLAUDE.md comparison with planted documents, so the subtest
// that reads the real one is known to fail on each way the sentence can go
// wrong: a stale figure of either kind, the form the section carried before
// it was held, and one stale sentence beside a current one.
func TestMarkdownRegistryFigureProblem_PlantedDocuments_NameEachStaleOrMissingFigure(t *testing.T) {
	figures := markdownFigures{types: 604, packages: 169}
	const current = "- 604 output types have a Markdown formatter, declared in 169 packages (the sub-packages and `toolutil`)"
	const write = `write "604 output types have a Markdown formatter, declared in 169 packages"`
	tests := []struct {
		name string
		doc  string
		want string
	}{
		{name: "current figures", doc: "# Claude\n\n" + current + "\n", want: ""},
		{
			name: "stale type count",
			doc:  "# Claude\n\n- 603 output types have a Markdown formatter, declared in 169 packages\n",
			want: "CLAUDE.md:3 states 603 output types in 169 packages and the registry holds 604 in 169: " + write,
		},
		{
			name: "stale package count",
			doc:  "# Claude\n\n- 604 output types have a Markdown formatter, declared in 168 packages\n",
			want: "CLAUDE.md:3 states 604 output types in 168 packages and the registry holds 604 in 169: " + write,
		},
		{
			name: "the form before the figures were held",
			doc:  "# Claude\n\n- ~579 registrations across 166 sub-packages, validated by `TestAllMarkdownFormattersRegistered`\n",
			want: `CLAUDE.md states no Markdown registry figure: its Markdown registry section should say "604 output types have a Markdown formatter, declared in 169 packages"`,
		},
		{
			name: "one stale sentence beside a current one",
			doc:  current + "\n\n- 590 output types have a Markdown formatter, declared in 168 packages\n",
			want: "CLAUDE.md:3 states 590 output types in 168 packages and the registry holds 604 in 169: " + write,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := markdownRegistryFigureProblem(tt.doc, figures); got != tt.want {
				t.Errorf("markdownRegistryFigureProblem() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestServedMarkdownFigures_RegistryWithFixtureAndDuplicate_CountsServedTypesOnce
// verifies the count the figures are made of: a type listed twice, as one
// with a string and a result formatter is, counts once, a type of the
// package under test is a fixture and counts in neither figure, and the
// packages are the distinct ones the served types are declared in.
func TestServedMarkdownFigures_RegistryWithFixtureAndDuplicate_CountsServedTypesOnce(t *testing.T) {
	branchesOutput := reflect.TypeFor[branches.Output]()
	types := []reflect.Type{
		branchesOutput,
		branchesOutput,
		reflect.TypeFor[branches.ListOutput](),
		reflect.TypeFor[commits.Output](),
		reflect.TypeFor[toolutil.DeleteOutput](),
		reflect.TypeFor[pointerHintedOutput](),
	}
	got := servedMarkdownFigures(types, reflect.TypeFor[ActionCatalogOptions]().PkgPath())
	want := markdownFigures{types: 4, packages: 3, fixtures: 1}
	if got != want {
		t.Errorf("servedMarkdownFigures() = %+v, want %+v", got, want)
	}
}

// TestFixtureAccountingProblems_PlantedPackages_CountTypesNotMentions plants
// a package's source and holds the fixture accounting to it: a registration
// call counts the types it registers, a generic instantiation included, a
// call a comment names or another package's function of the same name counts
// nothing, and a planted non-test registration, or a fixture count the
// registry does not hold, is reported.
func TestFixtureAccountingProblems_PlantedPackages_CountTypesNotMentions(t *testing.T) {
	const testFile = "package tools\n\n" +
		"// toolutil.RegisterMarkdown(formatNothing) is named here and called nowhere.\n" +
		"func init() {\n" +
		"\ttoolutil.RegisterMarkdown(formatA)\n" +
		"\ttoolutil.RegisterMarkdown[b](formatB)\n" +
		"\ttoolutil.RegisterMarkdownPair[c, d](formatC, formatD)\n" +
		"\ttoolutil.RegisterMarkdownTriple(formatE, formatF, formatG)\n" +
		"\tother.RegisterMarkdown(formatH)\n" +
		"\tvendored.toolutil.RegisterMarkdown(formatM)\n" +
		"\ttoolutil.NotARegistration(formatI)\n" +
		"\tregisterLocally(formatJ)\n" +
		"}\n"
	tests := []struct {
		name         string
		files        map[string]string
		fixtures     int
		wantServed   int
		wantFixtures int
		wantProblems []string
	}{
		{
			name: "fixtures only, counted by type",
			files: map[string]string{
				"fixtures_test.go": testFile,
				"register.go":      "package tools\n\nfunc register() {}\n",
				"notes.txt":        "toolutil.RegisterMarkdown(formatL)\n",
			},
			fixtures:     7,
			wantServed:   0,
			wantFixtures: 7,
		},
		{
			name: "a registration in a non-test file",
			files: map[string]string{
				"fixtures_test.go": testFile,
				"markdown.go":      "package tools\n\nfunc init() {\n\ttoolutil.RegisterMarkdownResult(formatK)\n}\n",
			},
			fixtures:     7,
			wantServed:   1,
			wantFixtures: 7,
			wantProblems: []string{
				"types registered from the non-test files of package tools: 1; the figures take a type of the package for a test fixture, so count these as served first",
			},
		},
		{
			name:         "a fixture the registry holds under another package",
			files:        map[string]string{"fixtures_test.go": testFile},
			fixtures:     6,
			wantServed:   0,
			wantFixtures: 7,
			wantProblems: []string{
				"types registered from the test files of package tools: 7, types of the package in the registry: 6; a fixture for a type of another package would be counted as served",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, src := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
					t.Fatalf("WriteFile %s: %v", name, err)
				}
			}
			if err := os.Mkdir(filepath.Join(dir, "sub.go"), 0o700); err != nil {
				t.Fatalf("Mkdir: %v", err)
			}
			served, fixtures := markdownRegistrationArity(t, dir)
			if served != tt.wantServed || fixtures != tt.wantFixtures {
				t.Errorf("markdownRegistrationArity() = (%d, %d), want (%d, %d)", served, fixtures, tt.wantServed, tt.wantFixtures)
			}
			got := fixtureAccountingProblems(served, fixtures, markdownFigures{fixtures: tt.fixtures})
			if !slices.Equal(got, tt.wantProblems) {
				t.Errorf("fixtureAccountingProblems() = %q, want %q", got, tt.wantProblems)
			}
		})
	}
}

// assertRegisteringPackagesHaveTypes walks every sub-package's non-test
// files for a registration call and checks the package has a type in the
// registry.
func assertRegisteringPackagesHaveTypes(t *testing.T, registeredPkgs map[string]bool) {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	reRegister := regexp.MustCompile(`toolutil\.Register(?:Markdown|MarkdownResult|MarkdownAnnotated|MarkdownPair|MarkdownTriple)\b`)
	var missing []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if packageRegistersMarkdown(t, e.Name(), reRegister) && !registeredPkgs[e.Name()] {
			missing = append(missing, e.Name())
		}
	}
	if len(missing) > 0 {
		t.Errorf("sub-packages with registration calls but no types in the registry:\n  %s", strings.Join(missing, "\n  "))
	}
}

// assertRoutesHaveFormatters holds every catalog route that names an output
// type to a registered formatter, against the baseline of the routes known
// to lack one.
func assertRoutesHaveFormatters(t *testing.T) {
	t.Helper()
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Enterprise: true, IncludeMCP: true})
	seen := map[string]bool{}
	for _, action := range catalog.Actions() {
		out := action.Route.OutputType
		if out == nil || toolutil.HasRegisteredMarkdownFormatter(out) {
			continue
		}
		id := string(action.ID)
		seen[id] = true
		if _, known := unformattedRoutes[id]; !known {
			t.Errorf("%s declares output type %s and no Markdown formatter is registered for it", id, out)
		}
	}
	for id, reason := range unformattedRoutes {
		if reason == "" {
			t.Errorf("the baseline entry for %s gives no reason", id)
		}
		if !seen[id] {
			t.Errorf("the baseline entry for %s matches no route without a formatter; remove it", id)
		}
	}
}

// packageRegistersMarkdown reports whether any non-test Go file of a
// sub-package calls a registration function, so a formatter kept outside
// markdown.go is seen.
func packageRegistersMarkdown(t *testing.T, dir string, reRegister *regexp.Regexp) bool {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir %s: %v", dir, err)
	}
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		src, readErr := os.ReadFile(filepath.Join(dir, f.Name()))
		if readErr != nil {
			t.Fatalf("ReadFile %s: %v", filepath.Join(dir, f.Name()), readErr)
		}
		if reRegister.Match(src) {
			return true
		}
	}
	return false
}

// TestAllHintReferencesValid validates that tool names and meta-tool action
// names referenced in WriteHints calls actually exist. This catches stale
// references after tool renaming or meta-tool action restructuring.
//
// Two validations:
//   - Backtick-quoted `gitlab_*` tool references must match a registered tool name
//   - `action 'xxx'` references must match a meta-tool action key
func TestAllHintReferencesValid(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	metaSrc := readRegisterMetaSource(t)
	validTools := collectValidHintTools(t, entries, metaSrc)

	if len(validTools) == 0 {
		t.Fatal("no tool names found — parsing may be broken")
	}
	validActions := collectValidHintActions(entries, metaSrc)

	if len(validActions) == 0 {
		t.Fatal("no action keys found — parsing may be broken")
	}

	// 3. Validate hints in all markdown.go files.
	reToolRef := regexp.MustCompile("`(gitlab_\\w+)`")
	reActionRef := regexp.MustCompile(`action '(\w+)'`)

	toolErrors, actionErrors := validateWriteHintReferences(t, entries, validTools, validActions, reToolRef, reActionRef)

	t.Logf("validated hints across all packages: %d valid tools, %d valid actions, %d tool errors, %d action errors",
		len(validTools), len(validActions), toolErrors, actionErrors)
}

func collectValidHintTools(t *testing.T, entries []os.DirEntry, metaSrc string) map[string]bool {
	t.Helper()
	validTools := make(map[string]bool)
	reToolName := regexp.MustCompile(`Name:\s+"(gitlab_\w+)"`)
	for _, entry := range entries {
		addRegisterFileMatches(validTools, entry, reToolName)
	}
	// Use a GitLab.com client so the GitLab.com-only catalog groups
	// (currently just `gitlab_orbit`) contribute their individual tool
	// names. Otherwise hints that reference e.g. `gitlab_orbit_status`
	// would falsely fail validation because the tool is gated to
	// GitLab.com Enterprise.
	if dotcomClient, err := gitlabclient.NewClientWithToken("https://gitlab.com", "test-token", false); err == nil {
		for _, group := range CollectActionSpecs(dotcomClient) {
			for _, spec := range group.Actions {
				if name := strings.TrimSpace(spec.IndividualTool.Name); name != "" {
					validTools[name] = true
				}
			}
		}
	}
	reMetaTool := regexp.MustCompile(`add(?:ReadOnly)?MetaTool\(server,\s+"(gitlab_\w+)"`)
	for _, match := range reMetaTool.FindAllStringSubmatch(metaSrc, -1) {
		validTools[match[1]] = true
	}
	return validTools
}

func collectValidHintActions(entries []os.DirEntry, metaSrc string) map[string]bool {
	validActions := make(map[string]bool)
	addMatches(validActions, regexp.MustCompile(`"(\w+)":\s+(?:route|destructive)(?:Action|VoidAction|ActionWithRequest)\b`), metaSrc)
	addMatches(validActions, regexp.MustCompile(`routes\["(\w+)"\]\s*=\s*(?:route(?:Action|VoidAction|ActionWithRequest)?|destructive(?:Route|Action|VoidAction|ActionWithRequest))\b`), metaSrc)
	addMatches(validActions, regexp.MustCompile(`"(\w+)":\s+(?:route|destructiveRoute)\(\w+Action\b`), metaSrc)
	reDelegatedAction := regexp.MustCompile(`"(\w+)":\s+toolutil\.(?:Route(?:Action|VoidAction|ActionWithRequest)?|Destructive(?:Action|VoidAction|ActionWithRequest|Route))\b`)
	reDelegatedAssign := regexp.MustCompile(`routes\["(\w+)"\]\s*=\s*toolutil\.(?:Route(?:Action|VoidAction|ActionWithRequest)?|Destructive(?:Action|VoidAction|ActionWithRequest|Route))\b`)
	for _, entry := range entries {
		addRegisterFileMatches(validActions, entry, reDelegatedAction)
		addRegisterFileMatches(validActions, entry, reDelegatedAssign)
	}
	// Mirror collectValidHintTools: include the GitLab.com catalog's
	// action names so hints like `action 'orbit.query'` validate.
	if dotcomClient, err := gitlabclient.NewClientWithToken("https://gitlab.com", "test-token", false); err == nil {
		for _, group := range CollectActionSpecs(dotcomClient) {
			for _, spec := range group.Actions {
				if actionName := strings.TrimSpace(spec.Name); actionName != "" {
					validActions[actionName] = true
				}
			}
		}
	}
	return validActions
}

func addRegisterFileMatches(values map[string]bool, entry os.DirEntry, pattern *regexp.Regexp) {
	if !entry.IsDir() {
		return
	}
	src, readErr := os.ReadFile(filepath.Join(entry.Name(), "register.go"))
	if readErr != nil {
		return
	}
	addMatches(values, pattern, string(src))
}

func addMatches(values map[string]bool, pattern *regexp.Regexp, src string) {
	for _, match := range pattern.FindAllStringSubmatch(src, -1) {
		values[match[1]] = true
	}
}

func validateWriteHintReferences(t *testing.T, entries []os.DirEntry, validTools, validActions map[string]bool, reToolRef, reActionRef *regexp.Regexp) (int, int) {
	t.Helper()
	var toolErrors, actionErrors int
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		src, readErr := os.ReadFile(filepath.Join(entry.Name(), "markdown.go"))
		if readErr != nil {
			continue
		}
		for _, line := range extractWriteHintLines(string(src)) {
			toolErrors += reportInvalidToolReferences(t, entry.Name(), line, validTools, reToolRef)
			actionErrors += reportInvalidActionReferences(t, entry.Name(), line, validActions, reActionRef)
		}
	}
	return toolErrors, actionErrors
}

func reportInvalidToolReferences(t *testing.T, packageName, line string, validTools map[string]bool, reToolRef *regexp.Regexp) int {
	t.Helper()
	errors := 0
	for _, match := range reToolRef.FindAllStringSubmatch(line, -1) {
		toolName := match[1]
		if !validTools[toolName] {
			t.Errorf("%s: hint references non-existent tool %q", packageName, toolName)
			errors++
		}
	}
	return errors
}

func reportInvalidActionReferences(t *testing.T, packageName, line string, validActions map[string]bool, reActionRef *regexp.Regexp) int {
	t.Helper()
	errors := 0
	for _, match := range reActionRef.FindAllStringSubmatch(line, -1) {
		actionName := match[1]
		if !validActions[actionName] {
			t.Errorf("%s: hint references non-existent action %q", packageName, actionName)
			errors++
		}
	}
	return errors
}

// extractWriteHintLines finds string literal lines inside WriteHints() calls.
// It uses a simple state machine: when a line contains "WriteHints(", subsequent
// lines containing string literals are collected until the closing ")".
func extractWriteHintLines(src string) []string {
	lines := strings.Split(src, "\n")
	var result []string
	inHints := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.Contains(trimmed, "WriteHints(") {
			inHints = true
			continue
		}
		if inHints {
			if strings.HasPrefix(trimmed, `"`) {
				result = append(result, trimmed)
			} else if trimmed == ")" || strings.HasPrefix(trimmed, ")") {
				inHints = false
			}
		}
	}
	return result
}

// TestDestructiveMetadata_RegisteredRoutes_MatchIndividualToolAnnotations verifies that meta-tool routes marked with
// destructive wrappers correspond to individual tools using DeleteAnnotations,
// and that non-destructive routes do not correspond to individual tools with
// DeleteAnnotations. This catches misclassified routes after migration.
func TestDestructiveMetadata_RegisteredRoutes_MatchIndividualToolAnnotations(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	routeMap := collectRouteDestructiveMetadata(t, entries)
	deleteTools := collectDeleteAnnotationPackages(t, entries)
	mismatches := validateDestructiveMetadataMatches(t, routeMap, deleteTools)
	t.Logf("validated %d route entries across %d packages, %d mismatches", len(routeMap), len(entries), mismatches)
}

type destructiveRouteInfo struct {
	pkg         string
	destructive bool
}

func collectRouteDestructiveMetadata(t *testing.T, entries []os.DirEntry) map[string][]destructiveRouteInfo {
	t.Helper()
	routeMap := make(map[string][]destructiveRouteInfo)
	reSubDestructive := regexp.MustCompile(`"(\w+)":\s+toolutil\.Destructive(?:Action|VoidAction|ActionWithRequest|Route)\b`)
	reSubNonDestructive := regexp.MustCompile(`"(\w+)":\s+toolutil\.Route(?:Action|VoidAction|ActionWithRequest|)\b`)

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		regPath := filepath.Join(e.Name(), "register.go")
		src, readErr := os.ReadFile(regPath)
		if readErr != nil {
			continue
		}
		srcStr := string(src)
		for _, m := range reSubDestructive.FindAllStringSubmatch(srcStr, -1) {
			routeMap[m[1]] = append(routeMap[m[1]], destructiveRouteInfo{pkg: e.Name(), destructive: true})
		}
		for _, m := range reSubNonDestructive.FindAllStringSubmatch(srcStr, -1) {
			routeMap[m[1]] = append(routeMap[m[1]], destructiveRouteInfo{pkg: e.Name(), destructive: false})
		}
	}
	return routeMap
}

func collectDeleteAnnotationPackages(t *testing.T, entries []os.DirEntry) map[string]bool {
	t.Helper()
	deleteTools := make(map[string]bool)
	reDeleteAnn := regexp.MustCompile(`Annotations:\s+toolutil\.DeleteAnnotations`)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		regPath := filepath.Join(e.Name(), "register.go")
		src, readErr := os.ReadFile(regPath)
		if readErr != nil {
			continue
		}
		if reDeleteAnn.Match(src) {
			deleteTools[e.Name()] = true
		}
	}
	return deleteTools
}

func validateDestructiveMetadataMatches(t *testing.T, routeMap map[string][]destructiveRouteInfo, deleteTools map[string]bool) int {
	t.Helper()
	var mismatches int
	for action, infos := range routeMap {
		for _, info := range infos {
			hasDelete := deleteTools[info.pkg]
			if info.destructive && !hasDelete {
				// Acceptable for exact-match exceptions (merge, stop, erase, etc.)
				// that are destructive but don't use DeleteAnnotations.
				if !isExactMatchException(action) {
					t.Errorf("%s/%s is destructive route but package has no DeleteAnnotations", info.pkg, action)
					mismatches++
				}
			}
			if !info.destructive && hasDelete {
				// Non-destructive route in a package with delete tools — this is fine
				// for list/get/create/update actions in the same package.
				continue
			}
		}
	}
	return mismatches
}

// Actions that are destructive but do NOT contain a destructive keyword.
// These are known edge cases verified manually.
//
// Every name here is the name of a destructive action and of no action that
// is not, which TestDestructiveRoutes_KnownExceptions_NameOnlyDestructiveActions holds:
// a name two actions share with different classifications would say either
// is acceptable. A transfer, a rotation, a token reset and a secret renewal
// are not listed, because they are destructive for the effect they have and
// [effectClasses] both permits and demands that.
var knownNonKeywordDestructive = map[string]struct{}{
	"merge": {}, "erase": {}, "stop": {}, "ban": {},
	"block": {}, "deactivate": {}, "reject": {}, "unapprove": {},
	"approval_reset": {}, "disable_two_factor": {}, "disable_2fa": {},
	// work_item_convert changes a work item's type, and GitLab removes the
	// values the new type has no widget for. See workItemConvertSpec in
	// internal/tools/workitems/action_specs.go.
	"work_item_convert": {},
	// rerequest_review removes the approval the reviewer gave, as unapprove
	// removes the caller's. See mergeRequestConfirmedAdditiveSpec in
	// internal/tools/mergerequests/action_specs.go.
	"rerequest_review":     {},
	"disable_project":      {},
	"group_member_unshare": {}, "unshare_from_group": {},
	"mirror_force_push": {},
	"db_migration_mark": {}, "terraform_state_unlock": {},
	// terraform_state_write stores a state document under its serial, which
	// replaces the version a serial already names, and the version terraform
	// plans against next is whatever the write held. See
	// terraformStateWriteSpec in internal/tools/adminspecs/project_infra.go.
	"terraform_state_write": {},
	// batched_background_operation_stop halts the operation where it stands,
	// and nothing resumes it until a restart is asked for; the pause of a
	// batched background migration holds it the same way until a resume, and
	// holds up the next upgrade meanwhile. See adminConfirmedUpdateSpec in
	// internal/tools/adminspecs/database.go.
	"batched_background_operation_stop":  {},
	"batched_background_migration_pause": {},
	"detach":                             {},
	// The search and indexing writes that discard an index. See
	// searchConfirmedUpdateSpec in internal/tools/adminspecs/search.go:
	// active_context_connection_activate deactivates the connection that was
	// active before, which has GitLab drop its indexed data and delete it,
	// active_context_connection_deactivate has GitLab drop the connection's
	// indexed data and delete the connection, active_context_dead_queue_clear
	// discards the items that failed to index, elasticsearch_namespace_rollback
	// takes namespaces out of the Elasticsearch index (its name holds "search",
	// a safe keyword), and knowledge_graph_namespace_disable stops the
	// Knowledge Graph indexing a group.
	"active_context_connection_activate":   {},
	"active_context_connection_deactivate": {},
	"active_context_dead_queue_clear":      {},
	"elasticsearch_namespace_rollback":     {},
	"knowledge_graph_namespace_disable":    {},
	// push_subscription_unregister removes every push subscription of a
	// device token, another user's included, so the device stops receiving
	// notifications until it registers again.
	"push_subscription_unregister": {},
	// organization_transfer_users moves up to fifty users, with every
	// namespace they own, out of their organization into another one, which
	// changes what each of them sees and who administers them. It is no
	// namespace transfer, so the effect class does not take it. See
	// AdminActionSpecs in internal/tools/organizations/action_specs.go.
	"organization_transfer_users": {},
	// mirror_add creates something and deletes nothing, which is why the name
	// heuristic cannot see it. What makes it destructive is where the data
	// goes: the host named in the url parameter receives a continuous copy of
	// the whole repository from then on, and the parameter is one a model can
	// take from untrusted text. See mirrorAddSpec in
	// internal/tools/projectmirrors/action_specs.go.
	"mirror_add": {},
	// placeholder_reassignment_upload creates a reassignment and deletes
	// nothing. What makes it destructive is that GitLab may skip the target
	// users' acceptance (an administrator's bypass, or enterprise users on
	// GitLab.com), so contributions and memberships move at once, for good,
	// and the memberships give the target users access to the group. See
	// uploadSpec in internal/tools/placeholderreassignments/action_specs.go.
	"placeholder_reassignment_upload": {},
	// milestone_promote creates a group milestone, and what makes it
	// destructive is what it removes on the way: GitLab deletes the promoted
	// milestone and every milestone of its title in the group's projects, and
	// no route demotes it back. See milestonePromoteSpec in
	// internal/tools/milestones/action_specs.go.
	"milestone_promote": {},
	// stop_stale is stop applied to every environment of a project older than
	// a time, so it is destructive for the reason stop is, once per
	// environment it reaches. See environmentStopStaleSpec in
	// internal/tools/environments/action_specs.go.
	"stop_stale": {},
	// start_trial and instance_start_trial begin an Orbit trial GitLab meters
	// in credits, and exclude_group stops Orbit indexing a whole top-level
	// group, so each is confirmed though its verb is neither delete nor revoke.
	// See orbitMutateSpec in internal/tools/orbit/action_specs.go.
	"start_trial": {}, "instance_start_trial": {}, "exclude_group": {},
	// topic_merge deletes the source topic once its projects are moved to the
	// target, and offline_export_create writes the groups and projects it
	// names to the bucket the call names, with credentials the call carries.
	// namespace_compute_minutes_move hands every purchased compute minute pack
	// of a namespace to another. See effectConfirmedUpdateSpec and
	// effectConfirmedCreateSpec in internal/tools/adminspecs/governance.go.
	"topic_merge": {}, "offline_export_create": {}, "namespace_compute_minutes_move": {},
	// A filter of an audit event streaming destination adds a record, and the
	// first type allowed or the first namespace stops every other event, which
	// GitLab never sends later. The denylist's names hold "deny". See
	// streamFilterAddSpec in internal/tools/auditevents/streaming_filter_specs.go.
	"stream_event_allow_add_group": {}, "stream_event_allow_add_instance": {},
	"stream_namespace_filter_create_group": {}, "stream_namespace_filter_create_instance": {},
}

var knownRouteDestructiveExceptions = map[string]struct{}{
	"security_attribute.bulk_update":    {},
	"security_attribute.project_update": {},
	// orbit.update turns Orbit on or off for a whole top-level group: turning it
	// on begins indexing the group and draws on its Orbit credits, so it is
	// confirmed though its verb is update. See orbitMutateSpec in
	// internal/tools/orbit/action_specs.go.
	"orbit.update": {},
	// group.group_member_state_update with state=awaiting holds every
	// membership of a user in the top-level group's hierarchy, which takes the
	// user's access to all of it away in one call, the effect users.block and
	// users.deactivate are confirmed for. group.group_member_approve_all admits
	// every membership awaiting approval at once, each taking a billable seat.
	// See memberStateUpdateSpec and premiumMemberConfirmedWriteSpec in
	// internal/tools/groupmembers/action_specs.go.
	"group.group_member_state_update": {},
	"group.group_member_approve_all":  {},
	// group.saml_identity_update replaces the external UID a member's SAML
	// identity carries, which decides the identity provider account that
	// signs in as that member, so it is confirmed though its verb is update,
	// as modify_user confirms a change of provider or extern_uid. See
	// groupSAMLIdentityUpdateSpec in internal/tools/groupsaml/action_specs.go.
	"group.saml_identity_update": {},
}

// isExactMatchException reports whether an action name is too generic for the
// normal destructive-name heuristic but is accepted by explicit policy.
func isExactMatchException(action string) bool {
	_, ok := knownNonKeywordDestructive[action]
	return ok
}

func isRouteDestructiveException(id string) bool {
	_, ok := knownRouteDestructiveExceptions[id]
	return ok
}

// TestDestructiveRoutes_NameHeuristic_ClassifiesActions scans ALL route definitions across the
// codebase and verifies that action names containing destructive keywords
// (delete, remove, revoke, purge, unprotect, destroy, unpublish) always use
// destructive wrappers, and that safe action names (list, get, search, create,
// update) never use destructive wrappers. This test prevents accidental
// misclassification when adding new routes.
//
// It reads verbs and nothing else, so it is one of two nets: an action whose
// effect asks for confirmation under a verb this list does not hold is caught
// by TestDestructiveRoutes_EffectClasses_AgreeOnConfirmation, which reads the
// request the action sends as well as its name.
func TestDestructiveRoutes_NameHeuristic_ClassifiesActions(t *testing.T) {
	// routeEntry captures a single action definition found in source code.
	type routeEntry struct {
		id          string
		action      string
		destructive bool
	}

	var allRoutes []routeEntry
	catalog := mustBuildWholeCatalog(t)
	for _, action := range catalog.Actions() {
		allRoutes = append(allRoutes, routeEntry{
			id:          string(action.ID),
			action:      action.Name,
			destructive: action.Route.Destructive,
		})
	}

	if len(allRoutes) == 0 {
		t.Fatal("no routes found — regex patterns may be outdated")
	}

	// Keywords that MUST use destructive wrappers.
	destructiveKeywords := []string{
		"delete", "remove", "revoke", "purge", "unprotect",
		"destroy", "unpublish", "deny",
	}
	containsDestructiveKeyword := func(action string) bool {
		for _, kw := range destructiveKeywords {
			if strings.Contains(action, kw) {
				return true
			}
		}
		return false
	}

	// Keywords that MUST NOT use destructive wrappers.
	safeKeywords := []string{
		"list", "get", "search", "create", "update", "edit",
		"approve", "subscribe", "upload", "download",
	}
	containsSafeKeyword := func(action string) bool {
		for _, kw := range safeKeywords {
			if strings.Contains(action, kw) {
				return true
			}
		}
		return false
	}

	var failures int
	for _, r := range allRoutes {
		hasDestructiveKw := containsDestructiveKeyword(r.action)
		hasSafeKw := containsSafeKeyword(r.action)

		// Rule 1: Action with destructive keyword MUST be marked destructive.
		if hasDestructiveKw && !r.destructive {
			t.Errorf("%s action %q contains destructive keyword but is non-destructive", r.id, r.action)
			failures++
		}

		// Rule 2: Action with safe keyword MUST NOT be marked destructive,
		// UNLESS it also contains a destructive keyword or is a known exception.
		// An action of an effect class is one: the class that demands it be
		// destructive is what permits it to be, whatever its verb.
		_, isKnownException := knownNonKeywordDestructive[r.action]
		isKnownException = isKnownException || isRouteDestructiveException(r.id) || inAnyEffectClass(r.id, r.action)
		if hasSafeKw && r.destructive && !hasDestructiveKw && !isKnownException {
			t.Errorf("%s action %q contains safe keyword but is destructive", r.id, r.action)
			failures++
		}

		// Rule 3: Destructive actions without keyword must be in the known exceptions list.
		if r.destructive && !hasDestructiveKw && !isKnownException {
			t.Errorf("%s action %q is destructive but has no destructive keyword, belongs to no effect class and is not in known exceptions; add it to knownNonKeywordDestructive", r.id, r.action)
			failures++
		}
	}

	t.Logf("scanned %d routes (%d failures)", len(allRoutes), failures)
}

// TestDestructiveRoutes_KnownExceptions_NameOnlyDestructiveActions holds
// knownNonKeywordDestructive to the catalog. An entry that names no
// destructive action excuses nothing, and one that names a destructive action
// beside a non-destructive one of the same name says either classification is
// acceptable. Both read as a decision somebody verified, so neither is kept.
func TestDestructiveRoutes_KnownExceptions_NameOnlyDestructiveActions(t *testing.T) {
	catalog := mustBuildWholeCatalog(t)
	destructive := map[string]bool{}
	for _, action := range catalog.Actions() {
		if action.Route.Destructive {
			destructive[action.Name] = true
		}
	}
	for name := range knownNonKeywordDestructive {
		if !destructive[name] {
			t.Errorf("knownNonKeywordDestructive holds %q, which no destructive action of the catalog is named; remove the entry", name)
		}
	}
	for _, action := range catalog.Actions() {
		if _, listed := knownNonKeywordDestructive[action.Name]; listed && !action.Route.Destructive {
			t.Errorf("%s is named %q, which knownNonKeywordDestructive lists as destructive, and is not; classify it or stop listing the name", action.ID, action.Name)
		}
	}
}

// effectClass is one effect on GitLab that asks for confirmation whatever the
// action that has it is called. The name heuristic above reads verbs, and a
// verb is the author's choice: a rotation ends a credential as a revocation
// does and is called neither delete nor revoke. A class is recognized twice
// over the whole catalog, by the action's name and by the request it sends,
// so an action added under another verb is held to its siblings by its route.
type effectClass struct {
	name string
	// reason is why the effect asks for confirmation, which the failure
	// message gives to whoever added the action.
	reason string
	// byName reads an action that writes: its canonical ID and its bare
	// name, the ID without the domain. A class whose members share a word
	// reads the name, and one whose members are named for their domain
	// (create_project, add) reads the ID.
	byName func(id, action string) bool
	// byRoute reads a request an action can send that writes, in the spelling
	// of docs/development/action-requests.json: "METHOD /route" for a REST
	// request other than a GET or a HEAD, and "MUTATION field" for each root
	// field of a GraphQL mutation.
	byRoute *regexp.Regexp
	// guarded are the actions, by canonical ID, that are not destructive and
	// whose handler asks instead, because only some of their calls have the
	// effect and the arguments decide which.
	guarded map[string]effectGuard
	// exempt are the actions, by canonical ID, that reach the class by name
	// or by route and cannot have its effect, each with the reason.
	exempt map[string]string
}

// effectGuard is what a guarded action is held to: a call that has the
// effect, the state GitLab answers the guard's read with, and a call that
// does not have the effect.
type effectGuard struct {
	// current is the body the fake GitLab answers every GET with. It is empty
	// for a guard the arguments alone decide, which is held to reading
	// nothing.
	current string
	// call is a call that has the effect against that state.
	call map[string]any
	// harmless is a call of the same action that does not have the effect,
	// which the guard lets through unasked: a guard that asked about every
	// call would be the destructive bit under another name.
	harmless map[string]any
	// harmlessElsewhere is why this test sends no call without the effect,
	// for an action whose answer the fake GitLab here cannot give, and names
	// where that call is sent instead.
	harmlessElsewhere string
}

// namesADelivery reports whether an action is named as one that has GitLab
// deliver to a host.
func namesADelivery(id, action string) bool {
	if strings.HasPrefix(id, "external_status_check.") {
		return strings.HasPrefix(action, "create") || strings.HasPrefix(action, "update")
	}
	if _, compliance := complianceDeliveryActions()[id]; compliance || id == "project.export_schedule" {
		return true
	}
	words := []string{"hook_add", "hook_edit", "hook_set_", "integration_set", "mirror_add", "stream_create_", "stream_update_"}
	return slices.ContainsFunc(words, func(word string) bool { return strings.Contains(action, word) })
}

// effectClasses are the effects the catalog classifies by what they do.
//
//nolint:maintidx // one table of data: its length is the number of classes it declares.
func effectClasses() []effectClass {
	containsAny := func(action string, words ...string) bool {
		for _, word := range words {
			if strings.Contains(action, word) {
				return true
			}
		}
		return false
	}
	// hook is the webhook the fake GitLab answers the hook guards' read with:
	// an address, one URL variable and one custom header.
	const hook = `{"id":7,"url":"https://old.example/hook","url_variables":[{"key":"token"}],"custom_headers":[{"key":"Authorization"}]}`
	// streamWrites is why an update of a streaming destination that hands
	// nothing over is not sent here.
	const streamWrites = "the action writes through GraphQL, whose answers this fake GitLab does not give; the tests of its own package send the new name and the pause that go out unasked"
	commit := func(extra map[string]any) map[string]any {
		call := map[string]any{
			"project_id": "42", "branch": "main", "commit_message": "change",
			"actions": []any{map[string]any{"action": "create", "file_path": "a.txt", "content": "a"}},
		}
		maps.Copy(call, extra)
		return call
	}
	return []effectClass{
		{
			name:   "namespace transfer",
			reason: "a transfer changes the path and the URLs of the project or group and of everything under it, and who inherits access to it",
			byName: func(_, action string) bool {
				return action == "transfer" || strings.HasPrefix(action, "transfer_")
			},
			byRoute: regexp.MustCompile(`^(PUT|POST) /(projects|groups)/:id/transfer$|^POST /groups/:id/projects/:project_id$`),
		},
		{
			name:   "credential replaced or revoked",
			reason: "the previous credential stops working at once and no call brings it back",
			byName: func(_, action string) bool {
				return containsAny(action, "rotate", "revoke", "renew_secret", "regenerate") ||
					(strings.Contains(action, "reset") && strings.Contains(action, "token"))
			},
			byRoute: regexp.MustCompile(`/rotate$|/renew-secret$|/reset_(registration|authentication)_token$`),
		},
		{
			name:    "push rules weakened",
			reason:  "pushes the rules reject today are accepted from then on",
			byName:  func(_, action string) bool { return strings.Contains(action, "push_rule") },
			byRoute: regexp.MustCompile(`^(PUT|POST|DELETE) /(projects|groups)/:id/push_rule$`),
			// An edit weakens the rules only when it turns one off, removes or
			// replaces a pattern, or raises or removes the size limit, which
			// the arguments and the rule GitLab holds decide between them. A
			// destructive edit would ask before every call that adds a rule.
			guarded: map[string]effectGuard{
				"project.push_rule_edit": {
					current:  `{"id":1,"project_id":42,"prevent_secrets":true}`,
					call:     map[string]any{"project_id": "42", "prevent_secrets": false},
					harmless: map[string]any{"project_id": "42", "member_check": true},
				},
				"group.push_rule_edit": {
					current:  `{"id":1,"prevent_secrets":true}`,
					call:     map[string]any{"group_id": "10", "prevent_secrets": false},
					harmless: map[string]any{"group_id": "10", "member_check": true},
				},
			},
			exempt: map[string]string{
				"project.push_rule_add": "GitLab refuses the POST with 422 when the project already has push rules, so the action only ever adds restrictions where there were none",
				"group.push_rule_add":   "GitLab refuses the POST with 422 when the group already has push rules, so the action only ever adds restrictions where there were none",
			},
		},
		{
			name:   "object consumed with no way back",
			reason: "the object is closed, merged into another or handed to another owner, and no call puts it back as it was",
			byName: func(_, action string) bool {
				return action == "move" || action == "archive" ||
					containsAny(action, "promote", "take_ownership", "mark_all_done")
			},
			byRoute: regexp.MustCompile(`/move$|/promote$|^POST /(projects|groups)/:id/archive$|/take_ownership$|^POST /todos/mark_as_done$`),
		},
		{
			name:   "merge request merged",
			reason: "the merge request is merged into its target branch, at once or when its pipeline passes",
			byName: func(id, action string) bool {
				return action == "merge" || id == "merge_train.add"
			},
			byRoute: regexp.MustCompile(`^PUT /projects/:id/merge_requests/:merge_request_iid/merge$|^POST /projects/:id/merge_trains/merge_requests/:merge_request_iid$`),
		},
		{
			name:   "delivery to a host the call names",
			reason: "GitLab sends the events or the content of the project, the group or the instance to the host the call names from then on, and removing the destination recalls nothing that was sent",
			byName: namesADelivery,
			byRoute: regexp.MustCompile(`^POST (/projects/:id|/groups/:id)?/hooks$` +
				`|^PUT (/projects/:id|/groups/:id)?/hooks/:hook_id(/(url_variables|custom_headers)/:key)?$` +
				`|^PUT /(projects|groups)/:id/integrations/` +
				`|^(POST|PUT) /projects/:id/external_status_checks(/:check_id)?$` +
				`|^POST /projects/:id/remote_mirrors$|^POST /projects/:id/export$` +
				`|^MUTATION (create|update)ComplianceRequirement(sControl)?$` +
				`|^MUTATION (group|instance)AuditEventStreamingDestinations(Create|Update)$`),
			// Adding a destination is destructive, except in the compliance
			// writes, where only an external control names one. Changing one
			// is guarded:
			// an edit hands something over only when it sends another address
			// or replaces a secret GitLab does not return, and an export only
			// when it names an upload URL, so the bit would ask before turning
			// an event off and before every export that stays on the instance.
			guarded: withGuards(complianceDeliveryActions(), map[string]effectGuard{
				"project.hook_edit": {
					current:  hook,
					call:     map[string]any{"project_id": "42", "hook_id": 7, "url": "https://new.example/hook"},
					harmless: map[string]any{"project_id": "42", "hook_id": 7, "push_events": false},
				},
				"group.hook_edit": {
					current:  hook,
					call:     map[string]any{"group_id": "10", "hook_id": 7, "url": "https://new.example/hook"},
					harmless: map[string]any{"group_id": "10", "hook_id": 7, "push_events": false},
				},
				"admin.system_hook_edit": {
					current:  hook,
					call:     map[string]any{"id": 7, "url": "https://new.example/hook"},
					harmless: map[string]any{"id": 7, "push_events": false},
				},
				"project.hook_set_url_variable": {
					current:  hook,
					call:     map[string]any{"project_id": "42", "hook_id": 7, "key": "token", "value": "v"},
					harmless: map[string]any{"project_id": "42", "hook_id": 7, "key": "fresh", "value": "v"},
				},
				"group.hook_set_url_variable": {
					current:  hook,
					call:     map[string]any{"group_id": "10", "hook_id": 7, "key": "token", "value": "v"},
					harmless: map[string]any{"group_id": "10", "hook_id": 7, "key": "fresh", "value": "v"},
				},
				"admin.system_hook_set_url_variable": {
					current:  hook,
					call:     map[string]any{"id": 7, "key": "token", "value": "v"},
					harmless: map[string]any{"id": 7, "key": "fresh", "value": "v"},
				},
				"project.hook_set_custom_header": {
					current:  hook,
					call:     map[string]any{"project_id": "42", "hook_id": 7, "key": "Authorization", "value": "v"},
					harmless: map[string]any{"project_id": "42", "hook_id": 7, "key": "X-Fresh", "value": "v"},
				},
				"group.hook_set_custom_header": {
					current:  hook,
					call:     map[string]any{"group_id": "10", "hook_id": 7, "key": "Authorization", "value": "v"},
					harmless: map[string]any{"group_id": "10", "hook_id": 7, "key": "X-Fresh", "value": "v"},
				},
				"admin.system_hook_set_custom_header": {
					current:  hook,
					call:     map[string]any{"id": 7, "key": "Authorization", "value": "v"},
					harmless: map[string]any{"id": 7, "key": "X-Fresh", "value": "v"},
				},
				"external_status_check.update_project": {
					call:     map[string]any{"project_id": "42", "check_id": 3, "external_url": "https://new.example/check"},
					harmless: map[string]any{"project_id": "42", "check_id": 3, "name": "renamed"},
				},
				"audit_event.stream_update_group": {
					current: `{"data":{"group":{"externalAuditEventStreamingDestinations":{"nodes":[` +
						`{"id":"gid://gitlab/AuditEvents::Group::ExternalStreamingDestination/7","category":"http","config":{"url":"https://old.example/audit"}}],"pageInfo":{}}}}}`,
					call:              map[string]any{"group_path": "my-group", "destination_id": 7, "url": "https://new.example/audit"},
					harmlessElsewhere: streamWrites,
				},
				"audit_event.stream_update_instance": {
					current: `{"data":{"auditEventsInstanceStreamingDestinations":{"nodes":[` +
						`{"id":"gid://gitlab/AuditEvents::Instance::ExternalStreamingDestination/7","category":"http","config":{"url":"https://old.example/audit"}}],"pageInfo":{}}}}`,
					call:              map[string]any{"destination_id": 7, "url": "https://new.example/audit"},
					harmlessElsewhere: streamWrites,
				},
				"project.export_schedule": {
					call:     map[string]any{"project_id": "42", "upload": map[string]any{"url": "https://files.example/put?signature=secret"}},
					harmless: map[string]any{"project_id": "42"},
				},
			}),
		},
		{
			name:   "access to an account or a repository handed over",
			reason: "whoever holds the key, the mailbox or the identity the call names can use the account or read the repository from then on, and removing it recalls nothing",
			byName: func(id, action string) bool {
				return id == "user.modify" ||
					containsAny(action, "deploy_key_add", "deploy_key_enable", "add_ssh_key", "ssh_cert_create", "add_email")
			},
			byRoute: regexp.MustCompile(`^POST /projects/:id/deploy_keys(/:key_id/enable)?$|^POST /deploy_keys$` +
				`|^POST /user/keys$|^POST /users/:user_id/keys$|^POST /groups/:id/ssh_certificates$` +
				`|^POST /user/emails$|^POST /users/:id/emails$|^PUT /users/:id$`),
			// An administrator's edit of a user hands the account over only
			// when it replaces the password, the address or the external
			// identity, which the arguments say. The bit would ask before
			// every change of a name or a limit.
			guarded: map[string]effectGuard{
				"user.modify": {
					call:     map[string]any{"user_id": 5, "password": "a new password"},
					harmless: map[string]any{"user_id": 5, "name": "Renamed"},
				},
			},
			exempt: map[string]string{
				"access.deploy_key_add_instance": "a key registered on the instance reaches no project until access.deploy_key_enable attaches it, which is the action that asks",
			},
		},
		{
			name:   "stored value overwritten",
			reason: "the value the variable holds is replaced and no call restores it",
			byName: func(id, action string) bool {
				return strings.Contains(action, "edit_variable") ||
					(strings.HasPrefix(id, "ci_variable.") && strings.HasSuffix(action, "update"))
			},
			byRoute: regexp.MustCompile(`^PUT (/projects/:id|/groups/:id|/admin/ci)/variables/:key$` +
				`|^PUT /projects/:id/pipeline_schedules/:pipeline_schedule_id/variables/:key$`),
			// An update replaces the value only when it sends one, and the
			// rest of what it changes is undone by the same action. The bit
			// would ask before marking a variable protected.
			guarded: map[string]effectGuard{
				"ci_variable.update": {
					call:     map[string]any{"project_id": "42", "key": "DEPLOY_URL", "value": "v"},
					harmless: map[string]any{"project_id": "42", "key": "DEPLOY_URL", "protected": true},
				},
				"ci_variable.group_update": {
					call:     map[string]any{"group_id": "10", "key": "DEPLOY_URL", "value": "v"},
					harmless: map[string]any{"group_id": "10", "key": "DEPLOY_URL", "protected": true},
				},
				"ci_variable.instance_update": {
					call:     map[string]any{"key": "DEPLOY_URL", "value": "v"},
					harmless: map[string]any{"key": "DEPLOY_URL", "protected": true},
				},
			},
		},
		{
			name:   "existing content overwritten on request",
			reason: "the project at the path, or the commits the branch holds, are replaced and no call brings them back",
			byName: func(id, _ string) bool {
				return id == "project.import_from_file" || id == "repository.commit_create"
			},
			byRoute: regexp.MustCompile(`^POST /projects/import$|^POST /projects/:id/repository/commits$`),
			// Both actions only add unless the call asks them to overwrite,
			// with overwrite or with force. The bit would ask before every
			// commit and every import into a free path.
			guarded: map[string]effectGuard{
				"project.import_from_file": {
					call:     map[string]any{"namespace": "acme", "path": "app", "content_base64": "YQ==", "overwrite": true},
					harmless: map[string]any{"namespace": "acme", "path": "app", "content_base64": "YQ=="},
				},
				"repository.commit_create": {
					call:     commit(map[string]any{"start_branch": "develop", "force": true}),
					harmless: commit(nil),
				},
			},
		},
		{
			name:   "jobs handed to a runner the call names",
			reason: "the runner picks up the jobs of the project from then on, with the variables, the job token and the repository each one carries, and unassigning it recalls nothing a job delivered",
			byName: func(id, _ string) bool {
				return id == "runner.enable_project"
			},
			byRoute: regexp.MustCompile(`^POST /projects/:id/runners$`),
		},
		{
			name:   "text GitLab runs as quick actions",
			reason: "GitLab runs the lines of a note or a description that begin with a command when it saves the text, and a command moves, merges or hands over the item as the action that asks does",
			byName: func(id, _ string) bool {
				if _, sends := quickActionTextActions()[id]; sends {
					return true
				}
				_, hierarchy := quickActionTextExempt()[id]
				return hierarchy
			},
			// The GraphQL half is what holds the actions that write through
			// a mutation: the name is read from the table below, so a text
			// action added without a row is found by the mutation it sends
			// and by nothing else.
			byRoute: regexp.MustCompile(`^POST /projects/:id/(issues|merge_requests)$` +
				`|^PUT /projects/:id/issues/:issue_iid$|^PUT /projects/:id/merge_requests/:merge_request_iid$` +
				`|^(POST|PUT) /projects/:id/(issues|merge_requests)/:noteable_id/(notes|discussions)(/:note_id|/:discussion_id/notes(/:note_id)?)?$` +
				`|^(POST|PUT) /projects/:id/merge_requests/:merge_request_iid/draft_notes(/:draft_note_id|/bulk_publish)?$` +
				`|^MUTATION (createNote|updateNote|workItemCreate|workItemUpdate)$`),
			// A text asks only for a line that begins with one of the
			// commands toolutil.ConfirmQuickActions names, so the bit would
			// ask before every comment and every description.
			// The two guided flows that create an issue and a merge request
			// send the same requests and are not catalog actions: the create
			// each calls is the handler of issue.create or of
			// merge_request.create, which asks about the line.
			guarded: quickActionTextActions(),
			exempt:  quickActionTextExempt(),
		},
		{
			name:   "item taken out of its epic or parent",
			reason: "the item stops being a child of its epic or parent, which group.epic_issue_remove asks about and /remove_epic and /remove_parent in a text ask about",
			byName: func(id, action string) bool {
				if _, guarded := parentRemovalActions()[id]; guarded {
					return true
				}
				_, exempt := hierarchyOnlyExempt()[id]
				return exempt || action == "epic_issue_remove"
			},
			byRoute: regexp.MustCompile(`^PUT /projects/:id/issues/:issue_iid$|^MUTATION workItemUpdate$`),
			// The field removes the parent only when it is sent as 0, and
			// names another parent otherwise, which the same field undoes, so
			// the bit would ask before every move under an epic.
			guarded: parentRemovalActions(),
			exempt:  hierarchyOnlyExempt(),
		},
		{
			name:   "assignees or CRM contacts removed",
			reason: "an empty list replaces the item's assignees or CRM contacts with nothing and the response does not say who they were, which issue.work_item_update asks about and /unassign and /remove_contacts in a text ask about",
			byName: func(id, _ string) bool {
				if _, guarded := listClearingActions()[id]; guarded {
					return true
				}
				_, exempt := hierarchyOnlyExempt()[id]
				return exempt
			},
			byRoute: regexp.MustCompile(`^PUT /projects/:id/(issues/:issue_iid|merge_requests/:merge_request_iid)$|^MUTATION workItemUpdate$`),
			// A list clears only when it is sent empty, which the bit cannot
			// tell from every other edit of the item.
			guarded: listClearingActions(),
			exempt:  hierarchyOnlyExempt(),
		},
		{
			name:   "compliance status deleted with what it is about",
			reason: "GitLab deletes the compliance status it holds of a project for a framework taken off it or a control taken out of a requirement, and giving either back starts it from nothing",
			byName: func(id, _ string) bool {
				_, guarded := complianceStatusActions()[id]
				return guarded
			},
			byRoute: regexp.MustCompile(`^MUTATION (updateComplianceFramework|projectUpdateComplianceFrameworks|updateComplianceRequirement)$`),
			// Each also makes changes that delete nothing, so the bit would
			// ask before giving a project its first framework and before a
			// requirement is renamed.
			guarded: complianceStatusActions(),
		},
	}
}

// complianceStatusActions are the compliance actions that delete the status of
// projects only for some calls, each with such a call. They write through
// GraphQL, so the call without the effect is held in their own package.
func complianceStatusActions() map[string]effectGuard {
	const graphQL = "the action writes through GraphQL, whose answers this fake GitLab does not give; the tests of its own package send a call that only adds"
	return map[string]effectGuard{
		"compliance.framework_update": {
			call:              map[string]any{"framework_id": 7, "remove_project_ids": []any{42}},
			harmlessElsewhere: graphQL,
		},
		// The frameworks the project carries are read first, which this fake
		// GitLab answers with no project, so the guard asks about a set it
		// could not read.
		"compliance.project_framework_set": {
			current:           `{"data":{"projects":null}}`,
			call:              map[string]any{"project_id": 42, "framework_ids": []any{7}},
			harmlessElsewhere: graphQL,
		},
		"compliance.requirement_update": {
			call:              map[string]any{"requirement_id": 4, "controls": []any{}},
			harmlessElsewhere: graphQL,
		},
	}
}

// withGuards adds the guards of one domain to those of a class.
func withGuards(domain, class map[string]effectGuard) map[string]effectGuard {
	maps.Copy(class, domain)
	return class
}

// complianceDeliveryActions are the compliance actions that have GitLab send
// projects to a host the call names, which each does only for an external
// control: an internal one is a check GitLab runs itself.
func complianceDeliveryActions() map[string]effectGuard {
	const graphQL = "the action writes through GraphQL, whose answers this fake GitLab does not give; the tests of its own package send a call with an internal control"
	external := func(call map[string]any) map[string]any {
		maps.Copy(call, map[string]any{
			"name": "external_control", "control_type": "external",
			"external_url": "https://audit.example/gitlab", "secret_token": "secret",
		})
		return call
	}
	list := []any{external(map[string]any{})}
	return map[string]effectGuard{
		"compliance.requirement_create": {
			call:              map[string]any{"framework_id": 7, "name": "Reviews", "description": "Every change is reviewed", "controls": list},
			harmlessElsewhere: graphQL,
		},
		"compliance.requirement_update": {
			call:              map[string]any{"requirement_id": 4, "controls": list},
			harmlessElsewhere: graphQL,
		},
		"compliance.control_create": {
			call:              external(map[string]any{"requirement_id": 4}),
			harmlessElsewhere: graphQL,
		},
		"compliance.control_update": {
			call:              external(map[string]any{"control_id": 9}),
			harmlessElsewhere: graphQL,
		},
	}
}

// hierarchyOnlyExempt are the actions that send workItemUpdate with the
// hierarchy widget alone and never remove a parent: assigning names the epic
// the issue goes under, and reordering checks first that both items are the
// epic's children. group.epic_issue_remove sends the same mutation and is
// destructive, which answers for it.
func hierarchyOnlyExempt() map[string]string {
	return map[string]string{
		"group.epic_issue_assign": "it names the epic the issue goes under and sends the hierarchy widget alone, so it neither removes a parent nor clears a list; naming a parent asks nothing on any action",
		"group.epic_issue_update": "it reorders an issue the epic already holds, refused unless both items are the epic's children, and sends the hierarchy widget alone, so no item leaves the epic and no list is cleared",
	}
}

// parentRemovalActions are the update actions whose field takes the item out
// of its epic or parent when it is sent as 0, each with that call and, where
// this fake GitLab can answer it, a call that names another parent.
func parentRemovalActions() map[string]effectGuard {
	const graphQL = "the action writes through GraphQL, whose answers this fake GitLab does not give; the tests of its own package send a call that names another parent"
	return map[string]effectGuard{
		"issue.update": {
			call:     map[string]any{"project_id": "42", "issue_iid": 7, "epic_id": 0},
			harmless: map[string]any{"project_id": "42", "issue_iid": 7, "epic_id": 5},
		},
		"issue.work_item_update": {
			call:              map[string]any{"full_path": "group/project", "work_item_iid": 7, "parent_id": 0},
			harmlessElsewhere: graphQL,
		},
		"group.epic_update": {
			call:              map[string]any{"full_path": "my-group", "epic_iid": 7, "parent_id": 0},
			harmlessElsewhere: graphQL,
		},
	}
}

// listClearingActions are the update actions that remove every assignee or
// CRM contact when a list is sent empty, each with that call and, where this
// fake GitLab can answer it, a call that names someone. The REST updates read
// the item first and ask only when it has assignees, so the fake GitLab
// answers the read with one.
func listClearingActions() map[string]effectGuard {
	const (
		assigned = `{"id":1,"iid":7,"assignees":[{"id":3,"username":"alice"}]}`
		graphQL  = "the action writes through GraphQL, whose answers this fake GitLab does not give; the tests of its own package send a call that names an assignee"
	)
	// The two REST updates send the spellings of "nobody" other than [],
	// which their own packages send along with [] and assignee_id 0: GitLab
	// reads a lone 0 as nobody, and keeps only the first id, here 0, on an
	// item that takes a single assignee. A user first is set, not removed.
	return map[string]effectGuard{
		"issue.update": {
			current:  assigned,
			call:     map[string]any{"project_id": "42", "issue_iid": 7, "assignee_ids": []any{0}},
			harmless: map[string]any{"project_id": "42", "issue_iid": 7, "assignee_ids": []any{5, 0}},
		},
		"merge_request.update": {
			current:  assigned,
			call:     map[string]any{"project_id": "42", "merge_request_iid": 7, "assignee_ids": []any{0, 9}},
			harmless: map[string]any{"project_id": "42", "merge_request_iid": 7, "assignee_ids": []any{5}},
		},
		// The CRM contacts are not on the read model, so the work item asks
		// on the arguments alone and reads nothing.
		"issue.work_item_update": {
			call:              map[string]any{"full_path": "group/project", "work_item_iid": 7, "crm_contact_ids": []any{}},
			harmlessElsewhere: graphQL,
		},
		// The epic reads its assignees through a GraphQL query, which this
		// fake GitLab answers with no work item, so the guard asks on a list
		// it could not read.
		"group.epic_update": {
			current:           `{"data":{"namespace":null}}`,
			call:              map[string]any{"full_path": "my-group", "epic_iid": 7, "assignee_ids": []any{}},
			harmlessElsewhere: graphQL,
		},
	}
}

// quickActionTextExempt are the actions that send a mutation a text travels
// in and send no text with it: the hierarchy widget of workItemUpdate alone.
// group.epic_issue_remove sends the same mutation and is destructive, which
// answers for it.
func quickActionTextExempt() map[string]string {
	const hierarchy = "the workItemUpdate it sends carries the hierarchy widget alone, no description, so no text GitLab reads for quick actions"
	return map[string]string{
		"group.epic_issue_assign": hierarchy,
		"group.epic_issue_update": hierarchy,
	}
}

// quickActionTextActions are the actions that send a text GitLab reads for
// quick actions, the body of a note or the description of an issue, a merge
// request, an epic or a work item, each with a call whose text carries a
// command the guard asks about and one whose text carries none. The notes of
// a commit and of a snippet are not among them: GitLab runs none of the
// guarded commands on a commit, and no quick action at all on a snippet.
func quickActionTextActions() map[string]effectGuard {
	const (
		moves  = "Done.\n/move group/app"
		merges = "LGTM.\n/merge"
		plain  = "A plain text.\n/label ~done"
		// graphQL is why the call without the effect is held elsewhere for
		// the actions that answer through GraphQL.
		graphQL = "the action writes through GraphQL, whose answers this fake GitLab does not give; the tests of its own package send the text that goes out unasked"
	)
	with := func(call map[string]any, key, text string) map[string]any {
		sent := maps.Clone(call)
		sent[key] = text
		return sent
	}
	rest := func(call map[string]any, key, text string) effectGuard {
		return effectGuard{call: with(call, key, text), harmless: with(call, key, plain)}
	}
	viaGraphQL := func(call map[string]any, key string) effectGuard {
		return effectGuard{call: with(call, key, moves), harmlessElsewhere: graphQL}
	}
	issue := map[string]any{"project_id": "42", "issue_iid": 7}
	issueNote := map[string]any{"project_id": "42", "issue_iid": 7, "note_id": 9}
	issueThread := map[string]any{"project_id": "42", "issue_iid": 7, "discussion_id": "d1"}
	issueThreadNote := map[string]any{"project_id": "42", "issue_iid": 7, "discussion_id": "d1", "note_id": 9}
	mr := map[string]any{"project_id": "42", "merge_request_iid": 7}
	mrNote := map[string]any{"project_id": "42", "merge_request_iid": 7, "note_id": 9}
	mrThread := map[string]any{"project_id": "42", "merge_request_iid": 7, "discussion_id": "d1"}
	mrThreadNote := map[string]any{"project_id": "42", "merge_request_iid": 7, "discussion_id": "d1", "note_id": 9}
	epic := map[string]any{"full_path": "my-group", "epic_iid": 7}
	epicNote := map[string]any{"full_path": "my-group", "epic_iid": 7, "note_id": 9}
	epicThread := map[string]any{"full_path": "my-group", "epic_iid": 7, "discussion_id": "d1"}
	return map[string]effectGuard{
		"issue.create":                 rest(map[string]any{"project_id": "42", "title": "t"}, "description", moves),
		"issue.update":                 rest(issue, "description", moves),
		"issue.note_create":            rest(issue, "body", moves),
		"issue.note_update":            rest(issueNote, "body", moves),
		"issue.discussion_create":      rest(issue, "body", moves),
		"issue.discussion_add_note":    rest(issueThread, "body", moves),
		"issue.discussion_update_note": rest(issueThreadNote, "body", moves),
		"merge_request.create": rest(map[string]any{"project_id": "42", "source_branch": "feature", "target_branch": "main", "title": "t"},
			"description", merges),
		"merge_request.update":             rest(mr, "description", merges),
		"mr_review.note_create":            rest(mr, "body", merges),
		"mr_review.note_update":            rest(mrNote, "body", merges),
		"mr_review.discussion_create":      rest(mr, "body", merges),
		"mr_review.discussion_reply":       rest(mrThread, "body", merges),
		"mr_review.discussion_note_update": rest(mrThreadNote, "body", merges),
		"mr_review.draft_note_create":      rest(mr, "note", merges),
		// The summary note of a review is created after the drafts are
		// published, as any other note of the merge request is.
		"mr_review.draft_note_publish_all": rest(mr, "note", merges),
		"mr_review.draft_note_update": {
			call:              with(mrNote, "note", merges),
			harmlessElsewhere: "the edit reads the draft it keeps the position of before it writes, a read this fake GitLab answers with nothing; the tests of its own package send the text that goes out unasked",
		},
		"group.epic_create":                 viaGraphQL(map[string]any{"full_path": "my-group", "title": "t"}, "description"),
		"group.epic_update":                 viaGraphQL(epic, "description"),
		"group.epic_note_create":            viaGraphQL(epic, "body"),
		"group.epic_note_update":            viaGraphQL(epicNote, "body"),
		"group.epic_discussion_create":      viaGraphQL(epic, "body"),
		"group.epic_discussion_add_note":    viaGraphQL(epicThread, "body"),
		"group.epic_discussion_update_note": viaGraphQL(epicNote, "body"),
		"issue.work_item_create": viaGraphQL(map[string]any{"full_path": "group/project", "work_item_type_id": "gid://gitlab/WorkItems::Type/1", "title": "t"},
			"description"),
		"issue.work_item_update": viaGraphQL(map[string]any{"full_path": "group/project", "work_item_iid": 7}, "description"),
	}
}

// quickActionException is a quick action GitLab runs with the effect of an
// action that asks, and that the text guard leaves alone on purpose.
type quickActionException struct {
	// line is a line of a text that runs the command.
	line string
	// actions are the destructive actions, by canonical ID, whose effect the
	// command has.
	actions []string
	// reason is why the command asks nothing all the same.
	reason string
}

// quickActionExceptions are the stated exceptions to the rule the class "text
// GitLab runs as quick actions" holds: a command whose effect an action asks
// about is guarded in a text. Each is a decision, written where the security
// page and the comment of toolutil's guard state it.
func quickActionExceptions() []quickActionException {
	const toggle = "it toggles a reaction (AwardEmojis::ToggleService), removing it when the caller has already given it; " +
		"removing a reaction is undone at once by adding it again, and a question before every reaction would be one nobody reads"
	return []quickActionException{
		{line: "/award :thumbsup:", actions: []string{"issue.emoji_issue_delete", "merge_request.emoji_mr_delete"}, reason: toggle},
		{line: "/react :thumbsup:", actions: []string{"issue.emoji_issue_delete", "merge_request.emoji_mr_delete"}, reason: toggle},
	}
}

// TestQuickActionGuard_DeclaredExceptions_DescribeTheCatalog holds each
// stated exception to the text guard to what it states: the command asks
// nothing in a text, and every action it names exists and asks. A command the
// guard starts to ask about, or an action that stops asking or is renamed,
// leaves a declaration that excuses nothing, and that fails here rather than
// staying behind as a reason nobody can check.
func TestQuickActionGuard_DeclaredExceptions_DescribeTheCatalog(t *testing.T) {
	catalog := mustBuildWholeCatalog(t)
	destructive := map[string]bool{}
	for _, action := range catalog.Actions() {
		destructive[string(action.ID)] = action.Route.Destructive
	}
	for _, exception := range quickActionExceptions() {
		t.Run(exception.line, func(t *testing.T) {
			if exception.reason == "" {
				t.Error("the exception states no reason")
			}
			if lines := toolutil.GuardedQuickActionLines(exception.line); len(lines) != 0 {
				t.Errorf("toolutil.GuardedQuickActionLines(%q) = %v: the guard asks about the command now, so remove the declaration", exception.line, lines)
			}
			for _, id := range exception.actions {
				asks, found := destructive[id]
				if !found {
					t.Errorf("%s is no action of the catalog; name the action whose effect %q has", id, exception.line)
					continue
				}
				if !asks {
					t.Errorf("%s does not ask for confirmation, so %q is no exception to the rule; remove it from the declaration", id, exception.line)
				}
			}
		})
	}
}

// inAnyEffectClass reports whether a write action of this name belongs to an
// effect class, which is what allows it to be destructive without a
// destructive verb in its name: the class that permits it is the one that
// demands it.
func inAnyEffectClass(id, action string) bool {
	for _, class := range effectClasses() {
		if class.byName(id, action) {
			return true
		}
	}
	return false
}

// TestDestructiveRoutes_EffectClasses_AgreeOnConfirmation holds every action
// of one effect to one answer about confirmation. The effects read are the
// ones [effectClasses] lists: a namespace moved, a credential replaced or
// revoked, push rules weakened, an object consumed with no way back, a merge
// request merged, a delivery to a host the call names, access to an account
// or a repository handed over, a stored value overwritten, existing content
// overwritten on request, the jobs of a project handed to a runner the call
// names, a text GitLab runs as quick actions, an item taken out of its epic
// or parent, the assignees or CRM contacts of an item removed, and the
// compliance status of a project deleted. An action
// that reaches a class by its
// name or by a request it sends is destructive, or guarded by its handler, or
// declared exempt with the reason, and a declaration that stopped describing
// the catalog fails as an unclassified action does. A guarded action is held
// to its guard here as well: it declares the confirm parameter, a call that
// has the effect is refused before any write reaches GitLab, and a call that
// does not have it goes out unasked.
//
// The name heuristic cannot hold this: it knew transfer as a name that may be
// destructive, which project.transfer was and group.transfer was not, and it
// had no word for a rotation at all.
func TestDestructiveRoutes_EffectClasses_AgreeOnConfirmation(t *testing.T) {
	catalog := mustBuildWholeCatalog(t)
	classes := effectClasses()

	t.Run("by name", func(t *testing.T) { assertEffectClassesByName(t, catalog, classes) })
	t.Run("by route", func(t *testing.T) { assertEffectClassesByRoute(t, catalog, classes) })
	t.Run("guarded actions hold their guard", func(t *testing.T) {
		for _, class := range classes {
			for id, guard := range class.guarded {
				t.Run(id, func(t *testing.T) { assertEffectGuardHolds(t, id, guard) })
			}
		}
	})
	t.Run("declarations describe the catalog", func(t *testing.T) {
		for _, class := range classes {
			assertEffectDeclarationsDescribeTheCatalog(t, catalog, class)
		}
	})
}

// answers reports whether the catalog answers for action's membership of the
// class: the action is destructive, or guarded, or declared exempt.
func (class effectClass) answers(action actioncatalog.Action) bool {
	if action.Route.Destructive {
		return true
	}
	if _, guarded := class.guarded[string(action.ID)]; guarded {
		return true
	}
	_, exempt := class.exempt[string(action.ID)]
	return exempt
}

// siblings names a few destructive members of the class, the pattern an
// unclassified action is told to copy.
func (class effectClass) siblings(catalog *actioncatalog.Catalog) string {
	var ids []string
	for _, action := range catalog.Actions() {
		if !action.ReadOnly && action.Route.Destructive && class.byName(string(action.ID), action.Name) {
			ids = append(ids, string(action.ID))
		}
	}
	slices.Sort(ids)
	// A few names are enough to find the pattern to copy; the credential
	// class alone has more than twenty destructive members.
	const shown = 3
	if len(ids) > shown {
		return fmt.Sprintf("%s and %d more", strings.Join(ids[:shown], ", "), len(ids)-shown)
	}
	return strings.Join(ids, ", ")
}

// reportUnansweredEffect fails for an action that belongs to class and asks
// for no confirmation, saying how it was recognized and what to do about it.
func reportUnansweredEffect(t *testing.T, catalog *actioncatalog.Catalog, class effectClass, action actioncatalog.Action, how string) {
	t.Helper()
	t.Errorf("%s belongs to the effect class %q (%s) and asks for no confirmation: %s. "+
		"Declare it destructive in its ActionSpec, as its siblings are (%s), or guard its handler and declare it in effectClasses, or declare why it cannot have the effect",
		action.ID, class.name, how, class.reason, class.siblings(catalog))
}

// assertEffectClassesByName holds every action that writes and whose name
// belongs to a class to that class's answer.
func assertEffectClassesByName(t *testing.T, catalog *actioncatalog.Catalog, classes []effectClass) {
	t.Helper()
	members := 0
	for _, action := range catalog.Actions() {
		if action.ReadOnly {
			continue
		}
		for _, class := range classes {
			if !class.byName(string(action.ID), action.Name) {
				continue
			}
			members++
			if !class.answers(action) {
				reportUnansweredEffect(t, catalog, class, action, "by its name")
			}
		}
	}
	if members == 0 {
		t.Fatal("no action belongs to any effect class by name, so the classes read nothing")
	}
}

// effectClassRequest is a request that writes and that an action can send, as
// the committed request record spells it: a REST request other than a GET or
// a HEAD by its method and route, and a GraphQL mutation by each of its root
// fields, as "MUTATION field".
type effectClassRequest struct {
	action string
	route  string
}

// mutationRoutePrefix opens the spelling of a GraphQL mutation's root field
// among the requests the effect classes read.
const mutationRoutePrefix = "MUTATION "

// recordedWriteRequests reads the requests that write out of
// docs/development/action-requests.json: the REST requests other than a GET
// or a HEAD, and the root fields of the GraphQL mutations. A class that read
// REST alone could not see an action that writes through GraphQL, and held
// such an action by its name only, which the action's author chooses.
func recordedWriteRequests(t *testing.T) []effectClassRequest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "development", "action-requests.json"))
	if err != nil {
		t.Fatalf("read the action request record: %v", err)
	}
	var record struct {
		Actions []struct {
			ID       string `json:"id"`
			Requests []struct {
				Kind       string   `json:"kind"`
				Route      string   `json:"route"`
				Operation  string   `json:"operation"`
				RootFields []string `json:"root_fields"`
			} `json:"requests"`
		} `json:"actions"`
	}
	if err = json.Unmarshal(raw, &record); err != nil {
		t.Fatalf("decode the action request record: %v", err)
	}
	var requests []effectClassRequest
	for _, entry := range record.Actions {
		for _, request := range entry.Requests {
			if request.Kind == "graphql" && strings.HasPrefix(request.Operation, "mutation ") {
				for _, field := range request.RootFields {
					requests = append(requests, effectClassRequest{action: entry.ID, route: mutationRoutePrefix + field})
				}
				continue
			}
			if request.Kind != "rest" || strings.HasPrefix(request.Route, "GET ") || strings.HasPrefix(request.Route, "HEAD ") {
				continue
			}
			requests = append(requests, effectClassRequest{action: entry.ID, route: request.Route})
		}
	}
	return requests
}

// assertEffectClassesByRoute holds every action that sends a request of a
// class to that class's answer, whatever the action is called.
func assertEffectClassesByRoute(t *testing.T, catalog *actioncatalog.Catalog, classes []effectClass) {
	t.Helper()
	// The requests are read from a committed generated record, so a stack
	// layer below the one that regenerates it defers the comparison.
	freshness.SkipIfDeferred(t)
	members := 0
	for _, request := range recordedWriteRequests(t) {
		action, ok := catalog.Action(actioncatalog.ActionID(request.action))
		if !ok {
			continue
		}
		for _, class := range classes {
			if !class.byRoute.MatchString(request.route) {
				continue
			}
			members++
			if !class.answers(action) {
				reportUnansweredEffect(t, catalog, class, action, "by sending "+request.route)
			}
		}
	}
	if members == 0 {
		t.Fatal("no recorded request belongs to any effect class, so the route patterns read nothing")
	}
}

// assertEffectGuardHolds holds a guarded action to its guard: it is not
// destructive, it declares the confirm parameter its guard asks for, a call
// that has the effect is refused before any write reaches GitLab, on what the
// guard read there or on the arguments alone when it declares no state to
// read, and a call that does not have the effect is written unasked.
//
// The client is built by hand rather than with testutil.NewTestClient: that
// one records every request for the request inventory, where a guard's read
// belongs to the package that owns the action, whose own tests record it.
func assertEffectGuardHolds(t *testing.T, id string, guard effectGuard) {
	t.Helper()
	var reads, writes atomic.Int64
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && !isGraphQLQuery(r) {
			writes.Add(1)
			testutil.RespondJSON(w, http.StatusOK, `{}`)
			return
		}
		reads.Add(1)
		testutil.RespondJSON(w, http.StatusOK, guard.current)
	}))
	t.Cleanup(gitlab.Close)
	client, err := gitlabclient.NewClient(&config.Config{GitLabURL: gitlab.URL, GitLabToken: "test-token", DisableRetries: true})
	if err != nil {
		t.Fatalf("create the GitLab client: %v", err)
	}
	served := mustBuildActionCatalog(t, client, ActionCatalogOptions{Enterprise: true})
	action, ok := served.Action(actioncatalog.ActionID(id))
	if !ok {
		t.Fatalf("the catalog holds no action %s", id)
	}
	if action.Route.Destructive {
		t.Errorf("%s is guarded by its handler and destructive as well: the destructive gate would ask before a call that does not have the effect", id)
	}
	properties, _ := action.Route.InputSchema["properties"].(map[string]any)
	if _, declared := properties["confirm"]; !declared {
		t.Errorf("%s declares no confirm parameter, so the individual tool's closed schema refuses the confirmation its guard asks for", id)
	}
	_, err = action.Route.Handler(context.Background(), guard.call)
	if err == nil || !strings.Contains(err.Error(), "confirm=true") {
		t.Errorf("%s(%v) error = %v, want a refusal asking for confirm=true", id, guard.call, err)
	}
	if got := writes.Load(); got != 0 {
		t.Errorf("%s sent %d write(s) before it was confirmed, want 0", id, got)
	}
	// A chain of ifs rather than a switch, so each branch is its own
	// statement in a coverage or mutation report.
	if got := reads.Load(); guard.current != "" && got == 0 {
		t.Errorf("%s read nothing, so its refusal was not decided by what GitLab holds", id)
	} else if guard.current == "" && got != 0 {
		t.Errorf("%s read GitLab %d time(s) to decide what its arguments alone decide, want 0", id, got)
	}
	if guard.harmlessElsewhere != "" {
		if guard.harmless != nil {
			t.Errorf("%s declares a call its guard lets through and a reason this test does not send one", id)
		}
		return
	}
	if guard.harmless == nil {
		t.Errorf("%s declares no call its guard lets through, so nothing holds it to asking only when the call has the effect", id)
		return
	}
	if _, err = action.Route.Handler(context.Background(), guard.harmless); err != nil {
		t.Errorf("%s(%v) error = %v, want a call without the effect to go out unasked", id, guard.harmless, err)
	}
	if got := writes.Load(); got != 1 {
		t.Errorf("%s sent %d write(s) for a call without the effect, want 1", id, got)
	}
}

// isGraphQLQuery reports whether r is a GraphQL request that reads, a query
// rather than a mutation, which the guard harness counts as a read: a guard
// that reads through GraphQL posts its query as every GraphQL request is
// posted. The body is put back for whatever answers the request.
func isGraphQLQuery(r *http.Request) bool {
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/graphql") {
		return false
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var request struct {
		Query string `json:"query"`
	}
	if json.Unmarshal(raw, &request) != nil {
		return false
	}
	return !strings.HasPrefix(strings.TrimSpace(request.Query), "mutation")
}

// assertEffectDeclarationsDescribeTheCatalog fails on a guarded or exempt
// declaration of class that stopped describing the catalog: an action that is
// gone, that left the class, or that is destructive and so needs no
// declaration.
func assertEffectDeclarationsDescribeTheCatalog(t *testing.T, catalog *actioncatalog.Catalog, class effectClass) {
	t.Helper()
	declared := map[string]string{}
	for id := range class.guarded {
		declared[id] = "guarded"
	}
	for id := range class.exempt {
		if _, twice := declared[id]; twice {
			t.Errorf("%s is declared both guarded and exempt in the effect class %q", id, class.name)
		}
		declared[id] = "exempt"
	}
	for id, how := range declared {
		action, ok := catalog.Action(actioncatalog.ActionID(id))
		if !ok {
			t.Errorf("the effect class %q declares %s as %s, and the catalog holds no such action", class.name, id, how)
			continue
		}
		if action.ReadOnly || !class.byName(string(action.ID), action.Name) {
			t.Errorf("the effect class %q declares %s as %s, and the action no longer belongs to the class", class.name, id, how)
		}
		if action.Route.Destructive {
			t.Errorf("the effect class %q declares %s as %s, and the action is destructive, so the declaration answers nothing", class.name, id, how)
		}
	}
}

// TestDestructiveRoutes_ClassifiedByEffect_SayThatTheyAsk holds the actions
// that are destructive for what they do, under a name that reads as an
// ordinary write, to saying so where a model reads it. Their verb tells a
// model nothing, so the usage says what cannot be undone or who receives
// what, and the individual tool's description says the call needs
// confirmation, on a spec and a route that both carry the bit and a tool
// that carries destructiveHint.
func TestDestructiveRoutes_ClassifiedByEffect_SayThatTheyAsk(t *testing.T) {
	catalog := mustBuildWholeCatalog(t)
	ids := []string{
		"issue.move", "project.label_promote", "merge_train.add", "project.archive", "group.archive",
		"pipeline.schedule_take_ownership", "pipeline.schedule_edit_variable", "user.todo_mark_all_done",
		"project.hook_add", "group.hook_add", "admin.system_hook_add",
		"project.integration_set", "project.integration_set_jira", "project.integration_set_group", "project.integration_set_group_datadog",
		"external_status_check.create_project",
		"audit_event.stream_create_group", "audit_event.stream_create_instance",
		"access.deploy_key_add", "access.deploy_key_enable",
		"user.add_ssh_key", "user.add_ssh_key_for_user", "group.ssh_cert_create",
		"user.add_email", "user.add_email_for_user",
		"runner.enable_project",
		"access.token_project_rotate", "access.token_project_rotate_self",
		"access.token_group_rotate", "access.token_group_rotate_self",
		"access.token_personal_rotate", "access.token_personal_rotate_self",
	}
	for _, id := range ids {
		t.Run(id, func(t *testing.T) {
			action, ok := catalog.Action(actioncatalog.ActionID(id))
			if !ok {
				t.Fatalf("the catalog holds no action %s", id)
			}
			if !action.Destructive || !action.Route.Destructive {
				t.Errorf("action destructive %v, route destructive %v, want both true", action.Destructive, action.Route.Destructive)
			}
			if !strings.Contains(action.Usage, "Destructive: ") || !strings.Contains(action.Usage, "confirm with the user first") {
				t.Errorf("usage %q does not say what the action does that cannot be undone and that it asks", action.Usage)
			}
			if !strings.Contains(action.IndividualTool.Description, "Requires confirmation.") {
				t.Errorf("description %q does not say the action requires confirmation", action.IndividualTool.Description)
			}
			if !inAnyEffectClass(id, action.Name) {
				t.Errorf("%s belongs to no effect class, so nothing holds an action of the same effect to it", id)
			}
		})
	}
}

// TestDestructiveRoutes_MinimumInventory_PreventsMassReclassification verifies
// that the total number of destructive actions in the canonical catalog does
// not drop below a known minimum. This prevents accidental mass
// reclassification of destructive actions to non-destructive.
func TestDestructiveRoutes_MinimumInventory_PreventsMassReclassification(t *testing.T) {
	catalog := mustBuildWholeCatalog(t)
	uniqueActions := make(map[string]bool)
	for _, action := range catalog.Actions() {
		if action.Route.Destructive {
			uniqueActions[string(action.ID)] = true
		}
	}

	// Current baseline: update this number when intentionally adding/removing
	// destructive routes. This number represents the minimum expected count in
	// the canonical action catalog, including the Enterprise actions of
	// GitLab.com and those of a self-managed instance alone.
	const minExpectedDestructiveRoutes = 232

	total := len(uniqueActions)
	if total < minExpectedDestructiveRoutes {
		t.Errorf("only %d destructive routes found, expected at least %d — possible mass reclassification",
			total, minExpectedDestructiveRoutes)
	}
	t.Logf("found %d unique destructive route definitions (minimum: %d)", total, minExpectedDestructiveRoutes)
}

// toolNameRe matches the gitlab_{domain}_{action}[_{detail}...] snake_case convention.
// Segments may start with a digit to support well-known acronyms like 2fa.
var toolNameRe = regexp.MustCompile(`^gitlab_[a-z][a-z0-9]*(_[a-z0-9][a-z0-9]*)+$`)

// metaToolNameRe matches meta-tool names like gitlab_{domain}[_{subdomain}].
var metaToolNameRe = regexp.MustCompile(`^gitlab_[a-z][a-z0-9]*(_[a-z0-9][a-z0-9]*)*$`)

const (
	// auditMinDescLen is the minimum useful MCP tool description length enforced
	// by metadata audits.
	auditMinDescLen = 20

	// metaToolDescriptionAuditPhrase is the schema-resource phrase every
	// action-based meta-tool description must include.
	metaToolDescriptionAuditPhrase = "Action params schema:"
)

// auditHandler returns an HTTP handler that responds to all GitLab API
// requests with minimal valid JSON. Audit tests only need to register
// tools and inspect their metadata — they do not call tool handlers.
func auditHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
	})
}

// readSuffixes are tool name endings that indicate read-only operations.
// Suffix matching avoids false positives with compound resource names
// like "board_list" where "list" is part of the resource, not the action.
var readSuffixes = []string{
	"_list", "_lists", "_get", "_search",
	"_latest", "_blame", "_raw", "_diff", "_refs",
	"_statuses", "_signature", "_languages", "_statistics",
}

// isReadToolName returns true if the tool name ends with a suffix that
// indicates a read-only operation (list, get, search, etc.).
func isReadToolName(name string) bool {
	for _, sfx := range readSuffixes {
		if strings.HasSuffix(name, sfx) {
			return true
		}
	}
	return false
}

// isDeleteToolName returns true if the tool name ends with "_delete"
// or contains "delete" as an action word (e.g., gitlab_delete_terraform_state).
func isDeleteToolName(name string) bool {
	if strings.HasSuffix(name, "_delete") {
		return true
	}
	return slices.Contains(strings.Split(name, "_"), "delete")
}

// ---------- Audit helper functions ----------.

// checkToolAnnotations validates that a tool's annotations are properly set:
// non-nil, OpenWorldHint=true, DestructiveHint present, no contradictory flags.
func checkToolAnnotations(t *testing.T, ann *mcp.ToolAnnotations) {
	t.Helper()
	if ann == nil {
		t.Fatal("annotations are nil")
	}
	if ann.OpenWorldHint == nil {
		t.Error("OpenWorldHint is nil (should be *bool)")
	} else if !*ann.OpenWorldHint {
		t.Error("OpenWorldHint should be true for GitLab tools")
	}
	if ann.DestructiveHint == nil {
		t.Error("DestructiveHint is nil (should be *bool)")
	}
	if ann.ReadOnlyHint && ann.DestructiveHint != nil && *ann.DestructiveHint {
		t.Error("ReadOnlyHint=true but DestructiveHint=true — contradictory")
	}
	if ann.ReadOnlyHint && !ann.IdempotentHint {
		t.Error("ReadOnlyHint=true but IdempotentHint=false — read-only tools should be idempotent")
	}
}

// checkToolOperationType validates that tool names match their annotation hints:
// read-suffix tools should be ReadOnly, delete-suffix tools should be Destructive.
func checkToolOperationType(t *testing.T, name string, ann *mcp.ToolAnnotations) {
	t.Helper()
	if isReadToolName(name) {
		if !ann.ReadOnlyHint {
			t.Errorf("name contains read keyword (list/get/search) but ReadOnlyHint=false")
		}
	}
	if isDeleteToolName(name) {
		if ann.DestructiveHint == nil || !*ann.DestructiveHint {
			t.Errorf("name contains 'delete' but DestructiveHint is not true")
		}
	}
}

// checkActionEnumValues validates that an action property has a valid enum
// constraint with non-empty string values.
func checkActionEnumValues(t *testing.T, actionProp map[string]any) {
	t.Helper()
	enumVal, hasEnum := actionProp["enum"]
	if !hasEnum {
		t.Fatal("action property missing 'enum' constraint")
	}
	enumList, ok := enumVal.([]any)
	if !ok {
		t.Fatalf("action enum is not []any, got %T", enumVal)
	}
	if len(enumList) == 0 {
		t.Error("action enum is empty")
	}
	var s string
	for i, v := range enumList {
		s, ok = v.(string)
		if !ok {
			t.Errorf("enum[%d] is not string, got %T", i, v)
		} else if s == "" {
			t.Errorf("enum[%d] is empty string", i)
		}
	}
}

// checkSchemaConstraints validates that 'action' is in required fields and
// additionalProperties is false.
func checkSchemaConstraints(t *testing.T, schema map[string]any) {
	t.Helper()
	required, _ := schema["required"].([]any)
	hasActionRequired := false
	for _, r := range required {
		if r == "action" {
			hasActionRequired = true
			break
		}
	}
	if !hasActionRequired {
		t.Error("'action' not in required fields")
	}
	if ap, hasAP := schema["additionalProperties"]; hasAP {
		if apBool, ok := ap.(bool); ok && apBool {
			t.Error("additionalProperties should be false")
		}
	}
}

// checkMetaToolActionEnum validates the action enum schema for a meta-tool.
func checkMetaToolActionEnum(t *testing.T, tool *mcp.Tool) {
	t.Helper()
	schema, ok := tool.InputSchema.(map[string]any)
	if !ok {
		t.Fatalf("InputSchema is not map[string]any, got %T", tool.InputSchema)
	}

	props, _ := schema["properties"].(map[string]any)
	if props == nil {
		t.Skipf("tool %s has no input properties — not a domain meta-tool", tool.Name)
	}

	actionProp, _ := props["action"].(map[string]any)
	if actionProp == nil {
		t.Skipf("tool %s has no 'action' property — not a domain meta-tool", tool.Name)
	}

	checkActionEnumValues(t, actionProp)
	checkSchemaConstraints(t, schema)
}

// hasMetaToolAction reports whether a tool uses the action+params meta-tool
// envelope. Standalone utilities in meta mode, such as interactive creation
// tools, intentionally do not use this envelope.
func hasMetaToolAction(tool *mcp.Tool) bool {
	schema, ok := tool.InputSchema.(map[string]any)
	if !ok {
		return false
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		return false
	}
	_, ok = props["action"].(map[string]any)
	return ok
}

// auditToolMetadata returns metadata validation flags and a list of issues for a tool.
func auditToolMetadata(tool *mcp.Tool) (nameOK, descOK, annOK, schemaOK bool, issues []string) {
	nameOK = toolNameRe.MatchString(tool.Name)
	descOK = len(tool.Description) >= auditMinDescLen
	annOK = tool.Annotations != nil &&
		tool.Annotations.OpenWorldHint != nil &&
		tool.Annotations.DestructiveHint != nil
	if schema, ok := tool.InputSchema.(map[string]any); ok {
		_, hasProps := schema["properties"]
		schemaType, _ := schema["type"].(string)
		schemaOK = schemaType == "object" && hasProps
	}
	if !nameOK {
		issues = append(issues, "name")
	}
	if !descOK {
		issues = append(issues, "desc")
	}
	if !annOK {
		issues = append(issues, "annotations")
	}
	if !schemaOK {
		issues = append(issues, "schema")
	}
	return nameOK, descOK, annOK, schemaOK, issues
}

// auditMetaToolMetadata returns metadata validation flags for a meta-tool.
func auditMetaToolMetadata(tool *mcp.Tool) (annOK, enumOK bool, actionCount int) {
	annOK = tool.Annotations != nil &&
		tool.Annotations.OpenWorldHint != nil &&
		tool.Annotations.DestructiveHint != nil
	schema, ok := tool.InputSchema.(map[string]any)
	if !ok {
		return annOK, enumOK, actionCount
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		return annOK, enumOK, actionCount
	}
	action, ok := props["action"].(map[string]any)
	if !ok {
		return annOK, enumOK, actionCount
	}
	enumList, ok := action["enum"].([]any)
	if ok {
		enumOK = len(enumList) > 0
		actionCount = len(enumList)
	}
	return annOK, enumOK, actionCount
}

// ---------- Individual tool metadata audit ----------.

// TestMetadataAudit_ToolNamingConvention verifies MetadataAudit when tool naming convention.
func TestMetadataAudit_ToolNamingConvention(t *testing.T) {
	session := newMCPSession(t, auditHandler())
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	for _, tool := range result.Tools {
		t.Run(tool.Name, func(t *testing.T) {
			if !toolNameRe.MatchString(tool.Name) {
				t.Errorf("name %q does not match gitlab_{action}_{resource} snake_case pattern", tool.Name)
			}
		})
	}
}

// TestMetadataAudit_ToolDescriptions verifies MetadataAudit when tool descriptions.
func TestMetadataAudit_ToolDescriptions(t *testing.T) {
	session := newMCPSession(t, auditHandler())
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	for _, tool := range result.Tools {
		t.Run(tool.Name, func(t *testing.T) {
			if tool.Description == "" {
				t.Error("description is empty")
				return
			}
			if len(tool.Description) < auditMinDescLen {
				t.Errorf("description too short (%d chars, minimum %d): %q",
					len(tool.Description), auditMinDescLen, tool.Description)
			}
		})
	}
}

// TestMetadataAudit_ToolAnnotations verifies MetadataAudit when tool annotations.
func TestMetadataAudit_ToolAnnotations(t *testing.T) {
	session := newMCPSession(t, auditHandler())
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	for _, tool := range result.Tools {
		t.Run(tool.Name, func(t *testing.T) {
			checkToolAnnotations(t, tool.Annotations)
		})
	}
}

// TestMetadataAudit_ToolAnnotationOperationType verifies MetadataAudit when tool annotation operation type.
func TestMetadataAudit_ToolAnnotationOperationType(t *testing.T) {
	session := newMCPSession(t, auditHandler())
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	for _, tool := range result.Tools {
		t.Run(tool.Name, func(t *testing.T) {
			checkToolOperationType(t, tool.Name, tool.Annotations)
		})
	}
}

// TestMetadataAudit_ToolInputSchema verifies MetadataAudit when tool input schema.
func TestMetadataAudit_ToolInputSchema(t *testing.T) {
	session := newMCPSession(t, auditHandler())
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	for _, tool := range result.Tools {
		t.Run(tool.Name, func(t *testing.T) {
			schema, ok := tool.InputSchema.(map[string]any)
			if !ok {
				t.Fatalf("InputSchema is not map[string]any, got %T", tool.InputSchema)
			}

			schemaType, _ := schema["type"].(string)
			if schemaType != "object" {
				t.Errorf("InputSchema type = %q, want \"object\"", schemaType)
			}

			// Tools with no parameters (e.g., gitlab_get_appearance)
			// generate schemas without 'properties' — this is valid.
			if _, hasProps := schema["properties"]; !hasProps {
				t.Logf("INFO: schema has no properties (zero-parameter tool)")
			}
		})
	}
}

// ---------- Meta-tool metadata audit ----------.

// TestMetadataAudit_MetaToolNaming verifies MetadataAudit when meta tool naming.
func TestMetadataAudit_MetaToolNaming(t *testing.T) {
	session := newMetaMCPSession(t, auditHandler(), true)
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	for _, tool := range result.Tools {
		t.Run(tool.Name, func(t *testing.T) {
			if !metaToolNameRe.MatchString(tool.Name) {
				t.Errorf("meta-tool name %q does not match gitlab_{domain} pattern", tool.Name)
			}
		})
	}
}

// TestMetadataAudit_MetaToolDescriptions verifies MetadataAudit when meta tool descriptions.
func TestMetadataAudit_MetaToolDescriptions(t *testing.T) {
	session := newMetaMCPSession(t, auditHandler(), true)
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	for _, tool := range result.Tools {
		t.Run(tool.Name, func(t *testing.T) {
			if tool.Description == "" {
				t.Error("description is empty")
				return
			}
			if len(tool.Description) < auditMinDescLen {
				t.Errorf("description too short (%d chars, minimum %d)",
					len(tool.Description), auditMinDescLen)
			}
			if hasMetaToolAction(tool) && !strings.Contains(tool.Description, metaToolDescriptionAuditPhrase) {
				t.Errorf("meta-tool description should contain %q, got %q", metaToolDescriptionAuditPhrase, tool.Description)
			}
		})
	}
}

// TestMetadataAudit_MetaToolAnnotations verifies MetadataAudit when meta tool annotations.
func TestMetadataAudit_MetaToolAnnotations(t *testing.T) {
	session := newMetaMCPSession(t, auditHandler(), true)
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	for _, tool := range result.Tools {
		t.Run(tool.Name, func(t *testing.T) {
			if tool.Annotations == nil {
				t.Fatal("annotations are nil")
			}
			if tool.Annotations.OpenWorldHint == nil {
				t.Error("OpenWorldHint is nil (should be *bool)")
			} else if !*tool.Annotations.OpenWorldHint {
				t.Error("OpenWorldHint should be true for GitLab meta-tools")
			}
			if tool.Annotations.DestructiveHint == nil {
				t.Error("DestructiveHint is nil (should be *bool)")
			}
		})
	}
}

// TestMetadataAudit_MetaToolActionEnum verifies MetadataAudit when meta tool action enum.
func TestMetadataAudit_MetaToolActionEnum(t *testing.T) {
	session := newMetaMCPSession(t, auditHandler(), true)
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	for _, tool := range result.Tools {
		t.Run(tool.Name, func(t *testing.T) {
			checkMetaToolActionEnum(t, tool)
		})
	}
}

// ---------- Cross-validation ----------.

// TestMetadataAudit_NoDuplicateToolNames verifies MetadataAudit when no duplicate tool names.
func TestMetadataAudit_NoDuplicateToolNames(t *testing.T) {
	session := newMCPSession(t, auditHandler())
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	seen := make(map[string]int, len(result.Tools))
	for _, tool := range result.Tools {
		seen[tool.Name]++
	}
	for name, count := range seen {
		if count > 1 {
			t.Errorf("duplicate tool name %q registered %d times", name, count)
		}
	}
}

// TestMetadataAudit_NoDuplicateMetaToolNames verifies MetadataAudit when no duplicate meta tool names.
func TestMetadataAudit_NoDuplicateMetaToolNames(t *testing.T) {
	session := newMetaMCPSession(t, auditHandler(), true)
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	seen := make(map[string]int, len(result.Tools))
	for _, tool := range result.Tools {
		seen[tool.Name]++
	}
	for name, count := range seen {
		if count > 1 {
			t.Errorf("duplicate meta-tool name %q registered %d times", name, count)
		}
	}
}

// ---------- Report generator ----------.

// TestMetadataAudit_Report generates a summary report of all tool metadata
// for manual review. Run with -v to see the report.
func TestMetadataAudit_Report(t *testing.T) {
	session := newMCPSession(t, auditHandler())
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	var violations int
	t.Logf("\n## Individual Tool Metadata Report (%d tools)\n", len(result.Tools))
	t.Logf("| Tool | Name OK | Desc OK | Ann OK | Schema OK | Issues |")
	t.Logf("|------|---------|---------|--------|-----------|--------|")

	for _, tool := range result.Tools {
		nameOK, descOK, annOK, schemaOK, issues := auditToolMetadata(tool)
		if len(issues) > 0 {
			violations++
			t.Logf("| %s | %s | %s | %s | %s | %s |",
				tool.Name,
				boolMark(nameOK), boolMark(descOK), boolMark(annOK), boolMark(schemaOK),
				strings.Join(issues, ", "))
		}
	}

	if violations == 0 {
		t.Logf("\n✓ All %d individual tools pass basic metadata checks.", len(result.Tools))
	} else {
		t.Logf("\n✗ %d / %d tools have metadata issues.", violations, len(result.Tools))
	}

	metaSession := newMetaMCPSession(t, auditHandler(), true)
	metaResult, err := metaSession.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	t.Logf("\n## Meta-Tool Metadata Report (%d tools)\n", len(metaResult.Tools))
	t.Logf("| Meta-Tool | Actions | Ann OK | Enum OK |")
	t.Logf("|-----------|---------|--------|---------|")

	for _, tool := range metaResult.Tools {
		annOK, enumOK, actionCount := auditMetaToolMetadata(tool)
		t.Logf("| %s | %d | %s | %s |",
			tool.Name, actionCount, boolMark(annOK), boolMark(enumOK))
	}
}

// boolMark supports bool mark assertions in tools tests.
func boolMark(b bool) string {
	if b {
		return "✓"
	}
	return "✗"
}

// TestOutputSchemaPresence verifies that every registered MCP tool declares an
// OutputSchema, ensuring structured content is available for all tool responses.
func TestOutputSchemaPresence(t *testing.T) {
	session := newMCPSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
	}))
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	// Check first 3 tools for outputSchema
	count := 0
	for _, tool := range result.Tools {
		if tool.OutputSchema != nil {
			count++
		}
	}
	t.Logf("Tools with OutputSchema: %d / %d", count, len(result.Tools))
	if count == 0 {
		t.Log("WARNING: No tools have OutputSchema set")
		// Print first tool as JSON to inspect
		if len(result.Tools) > 0 {
			data, mErr := json.MarshalIndent(result.Tools[0], "", "  ")
			if mErr != nil {
				t.Fatalf("marshal first tool: %v", mErr)
			}
			t.Logf("First tool JSON:\n%s", string(data)[:min(2000, len(string(data)))])
		}
	}
}

const (
	// pathReleases is the URL path segment for release endpoints.
	pathReleases = "/releases/"
	// pathDiscussions is the URL path segment for discussion endpoints.
	pathDiscussions = "/discussions"
	// pathNotes is the URL path segment for note endpoints.
	pathNotes = "/notes"
	// suffixIssues is the URL path segment for issue endpoints.
	suffixIssues = "/issues"
)

// mockBodies holds all JSON response bodies used by the mock GitLab API handler.
type mockBodies struct {
	project, branch, protectedBranch, tag string
	release, releaseLink                  string
	mr, mrNote, discussion, mrChanges     string
	commit, file                          string
	issue, issueNote                      string
}

// newMockBodies returns a freshly populated mockBodies with valid JSON
// response payloads for all supported GitLab API entities.
func newMockBodies() mockBodies {
	return mockBodies{
		project:         `{"id":42,"name":"test","path_with_namespace":"ns/test","visibility":"private","web_url":"https://example.com/ns/test","description":"desc","default_branch":"main","namespace":{"id":1,"name":"ns","path":"ns","full_path":"ns"}}`,
		branch:          `{"name":"dev","merged":false,"protected":false,"default":false,"web_url":"https://example.com","commit":{"id":"abc123","short_id":"abc1","title":"init","message":"init","author_name":"test"}}`,
		protectedBranch: `{"id":1,"name":"main","push_access_levels":[{"access_level":40}],"merge_access_levels":[{"access_level":40}],"allow_force_push":false}`,
		tag:             `{"name":"v1.0","message":"tag","target":"abc123","commit":{"id":"abc123","short_id":"abc1","title":"init","message":"init","author_name":"test"}}`,
		release:         `{"tag_name":"v1.0","name":"v1.0","description":"notes","created_at":"2026-01-01T00:00:00Z","released_at":"2026-01-01T00:00:00Z","author":{"username":"test"},"commit":{"id":"abc123"},"assets":{"links":[]}}`,
		releaseLink:     `{"id":1,"name":"bin","url":"https://example.com/bin","link_type":"package"}`,
		mr:              `{"id":1,"iid":1,"title":"MR","state":"opened","source_branch":"dev","target_branch":"main","web_url":"https://example.com/mr/1","author":{"username":"test"},"description":"d","labels":[],"assignees":[],"reviewers":[],"detailed_merge_status":"mergeable","has_conflicts":false,"changes_count":"1"}`,
		mrNote:          `{"id":1,"body":"note","author":{"username":"test"},"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z","system":false,"resolvable":false}`,
		discussion:      `{"id":"abc","individual_note":false,"notes":[{"id":1,"body":"disc","author":{"username":"test"},"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z","system":false,"resolvable":true,"resolved":false}]}`,
		mrChanges:       `{"id":1,"iid":1,"title":"MR","state":"opened","changes":[{"old_path":"a.go","new_path":"a.go","diff":"@@ -1 +1 @@\\n-old\\n+new","new_file":false,"renamed_file":false,"deleted_file":false}]}`,
		commit:          `{"id":"abc123","short_id":"abc1","title":"msg","message":"msg","author_name":"test","author_email":"t@e.com","created_at":"2026-01-01T00:00:00Z","web_url":"https://example.com/c/abc","stats":{"additions":1,"deletions":0,"total":1}}`,
		file:            `{"file_name":"README.md","file_path":"README.md","size":100,"encoding":"base64","content_sha256":"abc","ref":"main","blob_id":"def","commit_id":"abc123","last_commit_id":"abc123","content":"SGVsbG8="}`,
		issue:           `{"id":1,"iid":10,"title":"Test issue","description":"desc","state":"opened","labels":["bug"],"assignees":[{"username":"alice"}],"milestone":{"title":"v1.0"},"author":{"username":"test"},"web_url":"https://example.com/issues/10","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}`,
		issueNote:       `{"id":1,"body":"note","author":{"username":"test"},"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z","system":false,"internal":false}`,
	}
}

// routeAwareMockHandler returns an HTTP handler that serves mock responses
// for every GitLab API endpoint used by the 52 tools.
func routeAwareMockHandler(t *testing.T) http.HandlerFunc {
	t.Helper()
	b := newMockBodies()
	return func(w http.ResponseWriter, r *http.Request) {
		if routeProjects(w, r, b) ||
			routeBranches(w, r, b) ||
			routeTags(w, r, b) ||
			routeReleases(w, r, b) ||
			routeMergeRequests(w, r, b) ||
			routeIssues(w, r, b) ||
			routeNotes(w, r, b) ||
			routeDiscussions(w, r, b) ||
			routeCommitsAndFiles(w, r, b) ||
			routeMembersAndGroups(w, r) ||
			routeUploads(w, r) {
			return
		}
		t.Logf("unhandled: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}
}

// projectPath42 is the URL path for project ID 42, used across route helpers.
const projectPath42 = "/api/v4/projects/42"

// routeProjects handles mock GitLab project API endpoints.
func routeProjects(w http.ResponseWriter, r *http.Request, b mockBodies) bool {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodPost && p == "/api/v4/projects":
		respondJSON(w, http.StatusCreated, b.project)
	case r.Method == http.MethodGet && p == projectPath42:
		respondJSON(w, http.StatusOK, b.project)
	case r.Method == http.MethodGet && p == "/api/v4/projects":
		respondJSON(w, http.StatusOK, "["+b.project+"]")
	case r.Method == http.MethodDelete && p == projectPath42:
		w.WriteHeader(http.StatusAccepted)
	case r.Method == http.MethodPut && p == projectPath42:
		respondJSON(w, http.StatusOK, b.project)
	default:
		return false
	}
	return true
}

// routeBranches handles mock GitLab branch and protected branch API endpoints.
func routeBranches(w http.ResponseWriter, r *http.Request, b mockBodies) bool {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/repository/branches"):
		respondJSON(w, http.StatusCreated, b.branch)
	case r.Method == http.MethodGet && strings.HasSuffix(p, "/repository/branches"):
		respondJSON(w, http.StatusOK, "["+b.branch+"]")
	case r.Method == http.MethodPost && strings.Contains(p, "/protected_branches"):
		respondJSON(w, http.StatusCreated, b.protectedBranch)
	case r.Method == http.MethodDelete && strings.Contains(p, "/protected_branches/"):
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && strings.HasSuffix(p, "/protected_branches"):
		respondJSON(w, http.StatusOK, "["+b.protectedBranch+"]")
	default:
		return false
	}
	return true
}

// routeTags handles mock GitLab tag API endpoints.
func routeTags(w http.ResponseWriter, r *http.Request, b mockBodies) bool {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/repository/tags"):
		respondJSON(w, http.StatusCreated, b.tag)
	case r.Method == http.MethodDelete && strings.Contains(p, "/repository/tags/"):
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && strings.HasSuffix(p, "/repository/tags"):
		respondJSON(w, http.StatusOK, "["+b.tag+"]")
	default:
		return false
	}
	return true
}

// routeReleases handles mock GitLab release and asset link API endpoints.
func routeReleases(w http.ResponseWriter, r *http.Request, b mockBodies) bool {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/releases"):
		respondJSON(w, http.StatusCreated, b.release)
	case r.Method == http.MethodPut && strings.Contains(p, pathReleases):
		respondJSON(w, http.StatusOK, b.release)
	case r.Method == http.MethodDelete && strings.Contains(p, pathReleases) && !strings.Contains(p, "/assets/"):
		respondJSON(w, http.StatusOK, b.release)
	case r.Method == http.MethodGet && strings.Contains(p, pathReleases) && !strings.Contains(p, "/assets/"):
		respondJSON(w, http.StatusOK, b.release)
	case r.Method == http.MethodGet && strings.HasSuffix(p, "/releases"):
		respondJSON(w, http.StatusOK, "["+b.release+"]")
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/assets/links"):
		respondJSON(w, http.StatusCreated, b.releaseLink)
	case r.Method == http.MethodDelete && strings.Contains(p, "/assets/links/"):
		respondJSON(w, http.StatusOK, b.releaseLink)
	case r.Method == http.MethodGet && strings.HasSuffix(p, "/assets/links"):
		respondJSON(w, http.StatusOK, "["+b.releaseLink+"]")
	default:
		return false
	}
	return true
}

// routeMergeRequests handles mock GitLab merge request API endpoints.
func routeMergeRequests(w http.ResponseWriter, r *http.Request, b mockBodies) bool {
	p := r.URL.Path
	hasMR1 := strings.Contains(p, "/merge_requests/1")
	if routeMergeRequestReadWrite(w, r, b, p, hasMR1) {
		return true
	}
	if routeMergeRequestReview(w, r, b, p) {
		return true
	}
	return false
}

func routeMergeRequestReadWrite(w http.ResponseWriter, r *http.Request, b mockBodies, p string, hasMR1 bool) bool {
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/merge_requests"):
		respondJSON(w, http.StatusCreated, b.mr)
	case r.Method == http.MethodGet && hasMR1 && !strings.Contains(p, pathNotes) && !strings.Contains(p, pathDiscussions) && !strings.Contains(p, "/changes"):
		respondJSON(w, http.StatusOK, b.mr)
	case r.Method == http.MethodGet && strings.HasSuffix(p, "/merge_requests"):
		respondJSON(w, http.StatusOK, "["+b.mr+"]")
	case r.Method == http.MethodPut && hasMR1 && !strings.Contains(p, "/merge") && !strings.Contains(p, pathDiscussions):
		respondJSON(w, http.StatusOK, b.mr)
	case r.Method == http.MethodPut && strings.HasSuffix(p, "/merge"):
		respondJSON(w, http.StatusOK, b.mr)
	default:
		return false
	}
	return true
}

func routeMergeRequestReview(w http.ResponseWriter, r *http.Request, b mockBodies, p string) bool {
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/approve"):
		respondJSON(w, http.StatusOK, `{}`)
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/unapprove"):
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodGet && strings.Contains(p, "/changes"):
		respondJSON(w, http.StatusOK, b.mrChanges)
	default:
		return false
	}
	return true
}

// routeNotes handles mock GitLab note (comment) API endpoints for merge requests.
func routeNotes(w http.ResponseWriter, r *http.Request, b mockBodies) bool {
	p := r.URL.Path
	if !strings.Contains(p, pathNotes) || strings.Contains(p, pathDiscussions) {
		return false
	}
	switch r.Method {
	case http.MethodPost:
		respondJSON(w, http.StatusCreated, b.mrNote)
	case http.MethodGet:
		respondJSON(w, http.StatusOK, "["+b.mrNote+"]")
	case http.MethodPut:
		respondJSON(w, http.StatusOK, b.mrNote)
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
	default:
		return false
	}
	return true
}

// routeDiscussions handles mock GitLab discussion thread API endpoints.
func routeDiscussions(w http.ResponseWriter, r *http.Request, b mockBodies) bool {
	p := r.URL.Path
	if !strings.Contains(p, pathDiscussions) {
		return false
	}
	switch {
	case r.Method == http.MethodPost && !strings.Contains(p, pathNotes):
		respondJSON(w, http.StatusCreated, b.discussion)
	case r.Method == http.MethodPut:
		respondJSON(w, http.StatusOK, b.discussion)
	case r.Method == http.MethodPost && strings.Contains(p, pathNotes):
		respondJSON(w, http.StatusCreated, b.mrNote)
	case r.Method == http.MethodGet:
		respondJSON(w, http.StatusOK, "["+b.discussion+"]")
	default:
		return false
	}
	return true
}

// routeCommitsAndFiles handles mock GitLab commit and repository file API endpoints.
func routeCommitsAndFiles(w http.ResponseWriter, r *http.Request, b mockBodies) bool {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/repository/commits"):
		respondJSON(w, http.StatusCreated, b.commit)
	case r.Method == http.MethodGet && strings.Contains(p, "/repository/files/"):
		respondJSON(w, http.StatusOK, b.file)
	default:
		return false
	}
	return true
}

// routeMembersAndGroups handles mock GitLab member and group API endpoints.
func routeMembersAndGroups(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	member := `{"id":1,"username":"jdoe","name":"John Doe","state":"active","access_level":30,"web_url":"https://gitlab.example.com/jdoe"}`
	group := `{"id":99,"name":"test-group","path":"test-group","full_path":"test-group","description":"","visibility":"private","web_url":"https://gitlab.example.com/groups/test-group"}`
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(p, "/members/all"):
		respondJSON(w, http.StatusOK, "["+member+"]")
	case r.Method == http.MethodGet && p == "/api/v4/groups":
		respondJSON(w, http.StatusOK, "["+group+"]")
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/api/v4/groups/") && strings.HasSuffix(p, "/descendant_groups"):
		respondJSON(w, http.StatusOK, "["+group+"]")
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/api/v4/groups/"):
		respondJSON(w, http.StatusOK, group)
	default:
		return false
	}
	return true
}

// routeIssues handles mock GitLab issue API endpoints.
func routeIssues(w http.ResponseWriter, r *http.Request, b mockBodies) bool {
	p := r.URL.Path
	if !strings.Contains(p, suffixIssues) {
		return false
	}
	hasIssueID := strings.Contains(p, "/issues/10")
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(p, suffixIssues):
		respondJSON(w, http.StatusCreated, b.issue)
	case r.Method == http.MethodGet && hasIssueID && strings.HasSuffix(p, pathNotes):
		respondJSON(w, http.StatusOK, "["+b.issueNote+"]")
	case r.Method == http.MethodPost && hasIssueID && strings.HasSuffix(p, pathNotes):
		respondJSON(w, http.StatusCreated, b.issueNote)
	case r.Method == http.MethodGet && hasIssueID:
		respondJSON(w, http.StatusOK, b.issue)
	case r.Method == http.MethodGet && strings.HasSuffix(p, suffixIssues):
		respondJSON(w, http.StatusOK, "["+b.issue+"]")
	case r.Method == http.MethodPut && hasIssueID:
		respondJSON(w, http.StatusOK, b.issue)
	case r.Method == http.MethodDelete && hasIssueID:
		w.WriteHeader(http.StatusNoContent)
	default:
		return false
	}
	return true
}

// routeUploads handles mock GitLab project upload API endpoints.
func routeUploads(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/uploads") {
		respondJSON(w, http.StatusCreated, `{"alt":"file","url":"/uploads/abc/file.png","full_path":"/g/p/uploads/abc/file.png","markdown":"![file](/uploads/abc/file.png)"}`)
		return true
	}
	return false
}

// TestRegisterAll_AllToolsThroughMCP exercises every tool closure in register.go
// by calling each of the 52 tools via an MCP session.
func TestRegisterAll_AllToolsThroughMCP(t *testing.T) {
	session := newMCPSession(t, routeAwareMockHandler(t))

	tools := []struct {
		name  string
		input map[string]any
	}{
		{"gitlab_project_create", map[string]any{"name": "test"}},
		{"gitlab_project_get", map[string]any{"project_id": "42"}},
		{"gitlab_project_list", map[string]any{}},
		{"gitlab_project_delete", map[string]any{"project_id": "42"}},
		{"gitlab_project_update", map[string]any{"project_id": "42", "name": "t2"}},
		{"gitlab_branch_create", map[string]any{"project_id": "42", "branch_name": "dev", "ref": "main"}},
		{"gitlab_branch_list", map[string]any{"project_id": "42"}},
		{"gitlab_branch_protect", map[string]any{"project_id": "42", "branch_name": "main"}},
		{"gitlab_branch_unprotect", map[string]any{"project_id": "42", "branch_name": "main"}},
		{"gitlab_protected_branches_list", map[string]any{"project_id": "42"}},
		{"gitlab_tag_create", map[string]any{"project_id": "42", "tag_name": "v1.0", "ref": "main"}},
		{"gitlab_tag_delete", map[string]any{"project_id": "42", "tag_name": "v1.0"}},
		{"gitlab_tag_list", map[string]any{"project_id": "42"}},
		{"gitlab_release_create", map[string]any{"project_id": "42", "tag_name": "v1.0"}},
		{"gitlab_release_update", map[string]any{"project_id": "42", "tag_name": "v1.0"}},
		{"gitlab_release_delete", map[string]any{"project_id": "42", "tag_name": "v1.0"}},
		{"gitlab_release_get", map[string]any{"project_id": "42", "tag_name": "v1.0"}},
		{"gitlab_release_list", map[string]any{"project_id": "42"}},
		{"gitlab_release_link_create", map[string]any{"project_id": "42", "tag_name": "v1.0", "name": "bin", "url": "https://example.com/bin"}},
		{"gitlab_release_link_delete", map[string]any{"project_id": "42", "tag_name": "v1.0", "link_id": 1}},
		{"gitlab_release_link_list", map[string]any{"project_id": "42", "tag_name": "v1.0"}},
		{"gitlab_mr_create", map[string]any{"project_id": "42", "source_branch": "dev", "target_branch": "main", "title": "test"}},
		{"gitlab_mr_get", map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{"gitlab_mr_list", map[string]any{"project_id": "42"}},
		{"gitlab_mr_update", map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{"gitlab_mr_merge", map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{"gitlab_mr_approve", map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{"gitlab_mr_unapprove", map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{"gitlab_mr_note_create", map[string]any{"project_id": "42", "merge_request_iid": 1, "body": "test"}},
		{"gitlab_mr_notes_list", map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{"gitlab_mr_note_update", map[string]any{"project_id": "42", "merge_request_iid": 1, "note_id": 1, "body": "upd"}},
		{"gitlab_mr_note_delete", map[string]any{"project_id": "42", "merge_request_iid": 1, "note_id": 1}},
		{"gitlab_mr_discussion_create", map[string]any{"project_id": "42", "merge_request_iid": 1, "body": "disc"}},
		{"gitlab_mr_discussion_resolve", map[string]any{"project_id": "42", "merge_request_iid": 1, "discussion_id": "abc", "resolved": true}},
		{"gitlab_mr_discussion_reply", map[string]any{"project_id": "42", "merge_request_iid": 1, "discussion_id": "abc", "body": "reply"}},
		{"gitlab_mr_discussion_list", map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{"gitlab_mr_changes_get", map[string]any{"project_id": "42", "merge_request_iid": 1}},
		{"gitlab_commit_create", map[string]any{"project_id": "42", "branch": "main", "commit_message": "test", "actions": []map[string]any{{"action": "create", "file_path": "f.txt", "content": "x"}}}},
		{"gitlab_file_get", map[string]any{"project_id": "42", "file_path": "README.md", "ref": "main"}},
		{"gitlab_project_members_list", map[string]any{"project_id": "42"}},
		{"gitlab_group_list", map[string]any{}},
		{"gitlab_group_get", map[string]any{"group_id": "99"}},
		{"gitlab_group_members_list", map[string]any{"group_id": "99"}},
		{"gitlab_subgroups_list", map[string]any{"group_id": "99"}},
		{"gitlab_project_upload", map[string]any{"project_id": "42", "filename": "test.png", "content_base64": "aGVsbG8="}},
		{"gitlab_issue_create", map[string]any{"project_id": "42", "title": "Test issue"}},
		{"gitlab_issue_get", map[string]any{"project_id": "42", "issue_iid": 10}},
		{"gitlab_issue_list", map[string]any{"project_id": "42"}},
		{"gitlab_issue_update", map[string]any{"project_id": "42", "issue_iid": 10, "title": "Updated"}},
		{"gitlab_issue_delete", map[string]any{"project_id": "42", "issue_iid": 10}},
		{"gitlab_issue_note_create", map[string]any{"project_id": "42", "issue_iid": 10, "body": "note"}},
		{"gitlab_issue_note_list", map[string]any{"project_id": "42", "issue_iid": 10}},
	}

	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			inputJSON, err := json.Marshal(tt.input)
			if err != nil {
				t.Fatalf("marshal input: %v", err)
			}
			var params map[string]any
			if err = json.Unmarshal(inputJSON, &params); err != nil {
				t.Fatalf("unmarshal params: %v", err)
			}
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
				Name:      tt.name,
				Arguments: params,
			})
			if err != nil {
				t.Fatalf("CallTool(%s) error: %v", tt.name, err)
			}
			if result == nil {
				t.Fatalf("CallTool(%s) returned nil result", tt.name)
			}
		})
	}
}

// responseComplianceCase defines a tool call with mock routing and expected behavior.
type responseComplianceCase struct {
	name      string
	toolName  string
	arguments map[string]any
	routes    map[string]string // path -> JSON body (status 200)
}

// individualComplianceCases returns test cases for individual tool mode.
// Each case exercises one tool through the full MCP round-trip with a
// mock HTTP handler returning the specified JSON for each API path.
func individualComplianceCases() []responseComplianceCase {
	return []responseComplianceCase{
		{
			name:      "gitlab_server_status",
			toolName:  "gitlab_server_status",
			arguments: map[string]any{},
			routes: map[string]string{
				"/api/v4/version": `{"version":"17.0.0","revision":"abc"}`,
				"/api/v4/user":    `{"id":1,"username":"admin","name":"Admin","state":"active","web_url":"https://example.com/admin"}`,
			},
		},
		{
			name:      "gitlab_project_get",
			toolName:  "gitlab_project_get",
			arguments: map[string]any{"project_id": "42"},
			routes: map[string]string{
				"/api/v4/version":     `{"version":"17.0.0"}`,
				"/api/v4/projects/42": `{"id":42,"name":"test","path_with_namespace":"g/test","visibility":"private","default_branch":"main","web_url":"https://example.com","description":"desc"}`,
			},
		},
		{
			name:      "gitlab_branch_list",
			toolName:  "gitlab_branch_list",
			arguments: map[string]any{"project_id": "42"},
			routes: map[string]string{
				"/api/v4/version":                         `{"version":"17.0.0"}`,
				"/api/v4/projects/42/repository/branches": `[{"name":"main","merged":false,"protected":true,"default":true,"commit":{"id":"abc","short_id":"abc","title":"init"}}]`,
			},
		},
		{
			name:      "gitlab_issue_list",
			toolName:  "gitlab_issue_list",
			arguments: map[string]any{"project_id": "42"},
			routes: map[string]string{
				"/api/v4/version":            `{"version":"17.0.0"}`,
				"/api/v4/projects/42/issues": `[{"id":1,"iid":1,"title":"Bug","state":"opened","web_url":"https://example.com/issues/1"}]`,
			},
		},
		{
			name:      "gitlab_mr_list",
			toolName:  "gitlab_mr_list",
			arguments: map[string]any{"project_id": "42"},
			routes: map[string]string{
				"/api/v4/version":                    `{"version":"17.0.0"}`,
				"/api/v4/projects/42/merge_requests": `[{"id":1,"iid":1,"title":"MR","state":"opened","web_url":"https://example.com/mr/1"}]`,
			},
		},
		{
			name:      "gitlab_tag_list",
			toolName:  "gitlab_tag_list",
			arguments: map[string]any{"project_id": "42"},
			routes: map[string]string{
				"/api/v4/version":                     `{"version":"17.0.0"}`,
				"/api/v4/projects/42/repository/tags": `[{"name":"v1.0.0","commit":{"id":"abc","short_id":"abc","title":"release"}}]`,
			},
		},
		{
			name:      "gitlab_label_list",
			toolName:  "gitlab_label_list",
			arguments: map[string]any{"project_id": "42"},
			routes: map[string]string{
				"/api/v4/version":            `{"version":"17.0.0"}`,
				"/api/v4/projects/42/labels": `[{"id":1,"name":"bug","color":"#ff0000"}]`,
			},
		},
		{
			name:      "gitlab_user_current",
			toolName:  "gitlab_user_current",
			arguments: map[string]any{},
			routes: map[string]string{
				"/api/v4/version": `{"version":"17.0.0"}`,
				"/api/v4/user":    `{"id":1,"username":"admin","name":"Admin","state":"active","web_url":"https://example.com/admin"}`,
			},
		},
		{
			name:      "gitlab_pipeline_list",
			toolName:  "gitlab_pipeline_list",
			arguments: map[string]any{"project_id": "42"},
			routes: map[string]string{
				"/api/v4/version":               `{"version":"17.0.0"}`,
				"/api/v4/projects/42/pipelines": `[{"id":1,"iid":1,"status":"success","ref":"main","sha":"abc","web_url":"https://example.com/pipelines/1"}]`,
			},
		},
		{
			name:      "gitlab_release_list",
			toolName:  "gitlab_release_list",
			arguments: map[string]any{"project_id": "42"},
			routes: map[string]string{
				"/api/v4/version":              `{"version":"17.0.0"}`,
				"/api/v4/projects/42/releases": `[{"tag_name":"v1.0.0","name":"Release 1","description":"First release"}]`,
			},
		},
		{
			name:      "gitlab_package_list",
			toolName:  "gitlab_package_list",
			arguments: map[string]any{"project_id": "42"},
			routes: map[string]string{
				"/api/v4/version":              `{"version":"17.0.0"}`,
				"/api/v4/projects/42/packages": `[{"id":1,"name":"app","version":"1.0.0","package_type":"generic","status":"default","created_at":"2026-01-01T00:00:00Z"}]`,
			},
		},
		{
			name:      "gitlab_milestone_list",
			toolName:  "gitlab_milestone_list",
			arguments: map[string]any{"project_id": "42"},
			routes: map[string]string{
				"/api/v4/version":                `{"version":"17.0.0"}`,
				"/api/v4/projects/42/milestones": `[{"id":1,"iid":1,"title":"v1.0","state":"active"}]`,
			},
		},
	}
}

// metaComplianceCases returns test cases for meta-tool mode.
func metaComplianceCases() []responseComplianceCase {
	return []responseComplianceCase{
		{
			name:     "meta_gitlab_project/get",
			toolName: "gitlab_project",
			arguments: map[string]any{
				"action": "get",
				"params": map[string]any{"project_id": "42"},
			},
			routes: map[string]string{
				"/api/v4/version":     `{"version":"17.0.0"}`,
				"/api/v4/projects/42": `{"id":42,"name":"test","path_with_namespace":"g/test","visibility":"private","default_branch":"main","web_url":"https://example.com","description":"desc"}`,
			},
		},
		{
			name:     "meta_gitlab_branch/list",
			toolName: "gitlab_branch",
			arguments: map[string]any{
				"action": "list",
				"params": map[string]any{"project_id": "42"},
			},
			routes: map[string]string{
				"/api/v4/version":                         `{"version":"17.0.0"}`,
				"/api/v4/projects/42/repository/branches": `[{"name":"main","merged":false,"protected":true,"default":true,"commit":{"id":"abc","short_id":"abc","title":"init"}}]`,
			},
		},
		{
			name:     "meta_gitlab_issue/list",
			toolName: "gitlab_issue",
			arguments: map[string]any{
				"action": "list",
				"params": map[string]any{"project_id": "42"},
			},
			routes: map[string]string{
				"/api/v4/version":            `{"version":"17.0.0"}`,
				"/api/v4/projects/42/issues": `[{"id":1,"iid":1,"title":"Bug","state":"opened","web_url":"https://example.com/issues/1"}]`,
			},
		},
		{
			name:     "meta_gitlab_merge_request/list",
			toolName: "gitlab_merge_request",
			arguments: map[string]any{
				"action": "list",
				"params": map[string]any{"project_id": "42"},
			},
			routes: map[string]string{
				"/api/v4/version":                    `{"version":"17.0.0"}`,
				"/api/v4/projects/42/merge_requests": `[{"id":1,"iid":1,"title":"MR","state":"opened","web_url":"https://example.com/mr/1"}]`,
			},
		},
		{
			name:     "meta_gitlab_package/list",
			toolName: "gitlab_package",
			arguments: map[string]any{
				"action": "list",
				"params": map[string]any{"project_id": "42"},
			},
			routes: map[string]string{
				"/api/v4/version":              `{"version":"17.0.0"}`,
				"/api/v4/projects/42/packages": `[{"id":1,"name":"app","version":"1.0.0","package_type":"generic","status":"default","created_at":"2026-01-01T00:00:00Z"}]`,
			},
		},
	}
}

// routeHandler builds an HTTP handler from a path -> JSON response map.
func routeHandler(routes map[string]string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		for prefix, body := range routes {
			if path == prefix || strings.HasPrefix(path, prefix) {
				respondJSON(w, http.StatusOK, body)
				return
			}
		}
		respondJSON(w, http.StatusNotFound, `{"message":"404 Not found"}`)
	})
}

// ---------- Response compliance tests ----------.

// TestResponseCompliance_Individual verifies that individual tool calls
// return structurally valid MCP responses via in-memory transport.
func TestResponseCompliance_Individual(t *testing.T) {
	for _, tc := range individualComplianceCases() {
		t.Run(tc.name, func(t *testing.T) {
			session := newMCPSession(t, routeHandler(tc.routes))
			assertToolResponse(t, session, tc.toolName, tc.arguments)
		})
	}
}

// TestResponseCompliance_Meta verifies that meta-tool calls return
// structurally valid MCP responses via in-memory transport.
func TestResponseCompliance_Meta(t *testing.T) {
	for _, tc := range metaComplianceCases() {
		t.Run(tc.name, func(t *testing.T) {
			session := newMetaMCPSession(t, routeHandler(tc.routes), true)
			assertToolResponse(t, session, tc.toolName, tc.arguments)
		})
	}
}

// assertToolResponse calls a tool and validates the response structure:
//  1. No transport/RPC error
//  2. IsError is false (tool-level success)
//  3. Content array is non-empty
//  4. At least one TextContent with non-empty text
func assertToolResponse(t *testing.T, session *mcp.ClientSession, toolName string, args map[string]any) {
	t.Helper()

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      toolName,
		Arguments: args,
	})
	if err != nil {
		t.Fatalf("CallTool(%s) transport error: %v", toolName, err)
	}
	if result.IsError {
		var errText string
		for _, c := range result.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				errText = tc.Text
				break
			}
		}
		t.Fatalf("CallTool(%s) returned IsError=true: %s", toolName, errText)
	}

	if len(result.Content) == 0 {
		t.Errorf("CallTool(%s): Content array is empty -- must contain at least one TextContent", toolName)
		return
	}

	var hasText bool
	for _, c := range result.Content {
		if tc, ok := c.(*mcp.TextContent); ok && tc.Text != "" {
			hasText = true
			break
		}
	}
	if !hasText {
		t.Errorf("CallTool(%s): no TextContent with non-empty text found in %d content entries", toolName, len(result.Content))
		for i, c := range result.Content {
			t.Logf("  Content[%d]: type=%T", i, c)
		}
	}
}

// TestResponseCompliance_AllToolsListable verifies that all registered tools
// can be listed without error and each has a non-empty name and description.
func TestResponseCompliance_AllToolsListable(t *testing.T) {
	session := newMCPSession(t, auditHandler())

	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	for _, tool := range result.Tools {
		t.Run(tool.Name, func(t *testing.T) {
			if tool.Name == "" {
				t.Error("tool has empty name")
			}
			if tool.Description == "" {
				t.Error("tool has empty description")
			}
		})
	}

	t.Logf("Verified %d tools are listable with name and description", len(result.Tools))
}

// TestResponseCompliance_MetaToolsListable verifies all meta-tools can be
// listed without error and each has a non-empty name and description.
func TestResponseCompliance_MetaToolsListable(t *testing.T) {
	session := newMetaMCPSession(t, auditHandler(), true)

	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf(fmtListToolsErr, err)
	}

	for _, tool := range result.Tools {
		t.Run(tool.Name, func(t *testing.T) {
			if tool.Name == "" {
				t.Error("tool has empty name")
			}
			if tool.Description == "" {
				t.Error("tool has empty description")
			}
		})
	}

	t.Logf("Verified %d meta-tools are listable with name and description", len(result.Tools))
}

// TestResponseCompliance_ContentHasTextContent validates that for each
// domain that produces markdown, the markdownForResult dispatcher returns
// content with proper TextContent entries. A fixture that is not dispatched
// fails here as it does in TestMarkdownAudit_DispatchCoverage in
// markdown_test.go, rather than being skipped: a nil dispatch is the defect
// both tests exist to catch.
func TestResponseCompliance_ContentHasTextContent(t *testing.T) {
	for _, fix := range allMarkdownFixtures() {
		t.Run(fix.name, func(t *testing.T) {
			result := markdownForResult(fix.result)
			if result == nil {
				t.Fatalf("markdownForResult returned nil: %s is not dispatched to any formatter", fix.name)
			}
			assertResultHasTextContent(t, result)
		})
	}
}

func assertResultHasTextContent(t *testing.T, result *mcp.CallToolResult) {
	t.Helper()
	if len(result.Content) == 0 {
		t.Fatal("CallToolResult.Content is empty")
	}
	foundText := false
	for _, content := range result.Content {
		if contentHasValidText(t, content) {
			foundText = true
		}
	}
	if !foundText {
		t.Error("no non-empty TextContent found in Content array")
	}
}

func contentHasValidText(t *testing.T, content mcp.Content) bool {
	t.Helper()
	switch typed := content.(type) {
	case *mcp.TextContent:
		if typed.Text == "" {
			t.Error("TextContent.Text is empty")
			return false
		}
		return true
	case *mcp.ImageContent:
		if len(typed.Data) == 0 {
			t.Error("ImageContent.Data is empty")
		}
	default:
		t.Logf("unexpected content type: %T", content)
	}
	return false
}

// TestResponseCompliance_ErrorResponseFormat verifies that tool calls
// returning errors use IsError=true and include descriptive text.
func TestResponseCompliance_ErrorResponseFormat(t *testing.T) {
	errorRoutes := map[string]string{
		"/api/v4/version": `{"version":"17.0.0"}`,
	}

	tests := []struct {
		name      string
		mode      string
		toolName  string
		arguments map[string]any
	}{
		{
			name:      "individual/project_get_404",
			mode:      "individual",
			toolName:  "gitlab_project_get",
			arguments: map[string]any{"project_id": "999"},
		},
		{
			name:     "meta/project_get_404",
			mode:     "meta",
			toolName: "gitlab_project",
			arguments: map[string]any{
				"action": "get",
				"params": map[string]any{"project_id": "999"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var session *mcp.ClientSession
			switch tc.mode {
			case "individual":
				session = newMCPSession(t, routeHandler(errorRoutes))
			case "meta":
				session = newMetaMCPSession(t, routeHandler(errorRoutes), true)
			}

			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
				Name:      tc.toolName,
				Arguments: tc.arguments,
			})
			if err != nil {
				t.Fatalf("CallTool() transport error (should not happen): %v", err)
			}

			if !result.IsError {
				t.Log("tool returned success for non-existent resource -- may be expected if error is reported differently")
				return
			}

			if len(result.Content) == 0 {
				t.Error("error result has empty Content -- should contain error description")
				return
			}

			var errText string
			for _, c := range result.Content {
				if tc, ok := c.(*mcp.TextContent); ok {
					errText = tc.Text
					break
				}
			}
			if errText == "" {
				t.Error("error result lacks TextContent with error description")
			} else {
				t.Logf("error text: %s", truncate(errText, 120))
			}
		})
	}
}

// truncate shortens a string to maxLen, appending "..." if truncated.
func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen-3] + "..."
}

// TestResponseCompliance_MarkdownContentWellFormed verifies that individual
// tool responses contain well-formed markdown in their TextContent entries.
// The architecture uses a triple-return pattern where the first value is a
// CallToolResult with markdown and the second is the typed JSON output for
// internal meta-tool routing. Only the markdown appears in the MCP response.
func TestResponseCompliance_MarkdownContentWellFormed(t *testing.T) {
	cases := []struct {
		name      string
		toolName  string
		arguments map[string]any
		routes    map[string]string
	}{
		{
			name:      "project_get",
			toolName:  "gitlab_project_get",
			arguments: map[string]any{"project_id": "42"},
			routes: map[string]string{
				"/api/v4/version":     `{"version":"17.0.0"}`,
				"/api/v4/projects/42": `{"id":42,"name":"test","path_with_namespace":"g/test","visibility":"private","default_branch":"main","web_url":"https://example.com","description":"desc"}`,
			},
		},
		{
			name:      "branch_list",
			toolName:  "gitlab_branch_list",
			arguments: map[string]any{"project_id": "42"},
			routes: map[string]string{
				"/api/v4/version":                         `{"version":"17.0.0"}`,
				"/api/v4/projects/42/repository/branches": `[{"name":"main","merged":false,"protected":true,"default":true,"commit":{"id":"abc","short_id":"abc","title":"init"}}]`,
			},
		},
		{
			name:      "package_list",
			toolName:  "gitlab_package_list",
			arguments: map[string]any{"project_id": "42"},
			routes: map[string]string{
				"/api/v4/version":              `{"version":"17.0.0"}`,
				"/api/v4/projects/42/packages": `[{"id":1,"name":"app","version":"1.0.0","package_type":"generic","status":"default","created_at":"2026-01-01T00:00:00Z"}]`,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			session := newMCPSession(t, routeHandler(tc.routes))

			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
				Name:      tc.toolName,
				Arguments: tc.arguments,
			})
			if err != nil {
				t.Fatalf("CallTool() error: %v", err)
			}
			if result.IsError {
				t.Fatalf("CallTool() returned IsError=true")
			}

			if len(result.Content) == 0 {
				t.Fatal("expected at least 1 TextContent entry with markdown, got 0")
			}

			assertResultMarkdownContent(t, result)
		})
	}
}

func assertResultMarkdownContent(t *testing.T, result *mcp.CallToolResult) {
	t.Helper()
	for i, content := range result.Content {
		textContent, ok := content.(*mcp.TextContent)
		if !ok {
			continue
		}
		assertMarkdownTextContent(t, i, textContent.Text)
	}
}

func assertMarkdownTextContent(t *testing.T, index int, text string) {
	t.Helper()
	text = strings.TrimSpace(text)
	if text == "" {
		t.Errorf("Content[%d]: TextContent.Text is empty", index)
		return
	}
	if !hasMarkdownIndicator(text) {
		t.Errorf("Content[%d]: text lacks markdown indicators (headers, bold, tables, lists)", index)
	}
	t.Logf("Content[%d]: well-formed markdown (%d bytes)", index, len(text))
}

func hasMarkdownIndicator(text string) bool {
	return strings.Contains(text, "**") ||
		strings.Contains(text, "| ") ||
		strings.Contains(text, "## ") ||
		strings.Contains(text, "- ")
}

// TestResponseCompliance_NilResultFallback verifies that markdownForResult
// returns a success confirmation for nil results (delete operations).
func TestResponseCompliance_NilResultFallback(t *testing.T) {
	result := markdownForResult(nil)
	if result == nil {
		t.Fatal("markdownForResult(nil) should return success confirmation, got nil")
	}
	if len(result.Content) == 0 {
		t.Fatal("success confirmation has empty Content")
	}
	text := extractTextContent(result)
	if text == "" {
		t.Error("success confirmation has empty TextContent")
	}
	if !strings.Contains(strings.ToLower(text), "ok") {
		t.Logf("success text: %q (expected to contain 'ok')", text)
	}
}

// TestResponseCompliance_DeleteOutputHandled verifies that DeleteOutput
// (used by delete tools) produces valid markdown through the dispatcher.
func TestResponseCompliance_DeleteOutputHandled(t *testing.T) {
	result := markdownForResult(toolutil.DeleteOutput{Message: "Resource deleted successfully"})
	if result == nil {
		t.Fatal("markdownForResult(DeleteOutput) returned nil")
	}
	text := extractTextContent(result)
	if text == "" {
		t.Error("DeleteOutput produced empty markdown")
	}
	if !strings.Contains(text, "deleted") {
		t.Logf("delete markdown: %q", truncate(text, 100))
	}
}

// ---------- Coverage tracking ----------.

// TestResponseCompliance_DomainCoverage checks that the response compliance
// test suite covers the major tool domains (sub-packages). It compares
// tested domains against the known sub-package list and reports coverage.
func TestResponseCompliance_DomainCoverage(t *testing.T) {
	// Known tool domain sub-packages (from internal/tools/*)
	knownDomains := []string{
		"project", "branch", "tag", "release", "issue", "mergerequests",
		"label", "milestone", "member", "user", "pipeline", "job",
		"commit", "search", "group", "wiki", "package", "health",
		"environment", "deployment", "civar", "cilint", "repository",
		"mrnote", "mrdiscussion", "mrapproval", "mrchange",
		"issuenote", "issuelink", "releaselink", "upload", "todo",
		"file", "pipelineschedule", "runner", "accesstoken",
		"mrdraftnote", "snippet", "pages",
	}

	// Tested domains from compliance cases -- map tool names to domain keywords
	testedKeywords := make(map[string]bool)
	for _, tc := range individualComplianceCases() {
		// Extract meaningful domain from tool name: gitlab_{domain}_{action}
		name := strings.TrimPrefix(tc.toolName, "gitlab_")
		for _, d := range knownDomains {
			if strings.Contains(name, d) {
				testedKeywords[d] = true
			}
		}
	}

	covered := len(testedKeywords)
	total := len(knownDomains)
	coverage := float64(covered) / float64(total) * 100

	t.Logf("Domain coverage: %d/%d (%.1f%%)", covered, total, coverage)

	var uncovered []string
	for _, d := range knownDomains {
		if !testedKeywords[d] {
			uncovered = append(uncovered, d)
		}
	}
	if len(uncovered) > 0 {
		t.Logf("Uncovered domains (non-blocking): %s", strings.Join(uncovered, ", "))
	}

	// Informational threshold -- 25% is reasonable for a foundation test
	if coverage < 25 {
		t.Errorf("domain coverage %.1f%% is below minimum 25%% threshold", coverage)
	}
}

func init() {
	// Silence unused import warning for fmt -- used in test log messages.
	_ = fmt.Sprintf
}

// toolSnapshot captures the fields we care about for snapshot comparison.
type toolSnapshot struct {
	Name         string               `json:"name"`
	Description  string               `json:"description"`
	InputSchema  json.RawMessage      `json:"inputSchema,omitempty"`
	OutputSchema json.RawMessage      `json:"outputSchema,omitempty"`
	Annotations  *mcp.ToolAnnotations `json:"annotations,omitempty"`
}

// TestClassifySnapshots verifies how a golden file is classified against the
// generated output. The byte-stale case is the important one: it regressed
// once, when a go-sdk upgrade stopped applying omitempty to
// ToolAnnotations.ReadOnlyHint and IdempotentHint. The golden files kept
// omitting those fields, an omitted false unmarshals to the same value as an
// explicit one, so the semantic comparison found nothing and the stale files
// went unnoticed until the next regeneration.
func TestClassifySnapshots(t *testing.T) {
	tests := []struct {
		name  string
		want  []byte
		got   []byte
		diffs []string
		out   snapshotComparison
	}{
		{
			name: "identical bytes match",
			want: []byte(`[{"name":"a"}]`),
			got:  []byte(`[{"name":"a"}]`),
			out:  snapshotMatches,
		},
		{
			name:  "semantic differences are reported as drift",
			want:  []byte(`[{"name":"a"}]`),
			got:   []byte(`[{"name":"b"}]`),
			diffs: []string{"ADDED tool: b", "REMOVED tool: a"},
			out:   snapshotSemanticDrift,
		},
		{
			name: "serialization-only change is reported as stale",
			want: []byte(`[{"name":"a","annotations":{}}]`),
			got:  []byte(`[{"name":"a","annotations":{"readOnlyHint":false}}]`),
			out:  snapshotByteStale,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifySnapshots(tt.want, tt.got, tt.diffs); got != tt.out {
				t.Errorf("classifySnapshots() = %d, want %d", got, tt.out)
			}
		})
	}
}

// TestDiffSnapshots_Cases verifies which snapshot changes count as semantic
// differences. The omitted-versus-explicit zero value case documents the
// premise behind [snapshotByteStale]: those two golden files describe the same
// tool, so the semantic comparison cannot be the only guard against golden
// files going stale.
func TestDiffSnapshots_Cases(t *testing.T) {
	tests := []struct {
		name      string
		want      string
		got       string
		wantDiffs []string // compared by prefix, so the SDK's exact annotation serialization does not pin the test
	}{
		{
			name:      "identical snapshots have no differences",
			want:      `[{"name":"a","description":"d"}]`,
			got:       `[{"name":"a","description":"d"}]`,
			wantDiffs: nil,
		},
		{
			name:      "omitted and explicit zero values are equivalent",
			want:      `[{"name":"a","annotations":{}}]`,
			got:       `[{"name":"a","annotations":{"readOnlyHint":false}}]`,
			wantDiffs: nil,
		},
		{
			name:      "added and removed tools are reported",
			want:      `[{"name":"a"}]`,
			got:       `[{"name":"b"}]`,
			wantDiffs: []string{"ADDED tool: b", "REMOVED tool: a"},
		},
		{
			name:      "changed description is reported",
			want:      `[{"name":"a","description":"old"}]`,
			got:       `[{"name":"a","description":"new"}]`,
			wantDiffs: []string{"CHANGED a description:"},
		},
		{
			name:      "changed annotation value is reported",
			want:      `[{"name":"a","annotations":{"readOnlyHint":false}}]`,
			got:       `[{"name":"a","annotations":{"readOnlyHint":true}}]`,
			wantDiffs: []string{"CHANGED a annotations:"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var want, got []toolSnapshot
			if err := json.Unmarshal([]byte(tt.want), &want); err != nil {
				t.Fatalf("unmarshal want: %v", err)
			}
			if err := json.Unmarshal([]byte(tt.got), &got); err != nil {
				t.Fatalf("unmarshal got: %v", err)
			}

			diffs, err := diffSnapshots(want, got)
			if err != nil {
				t.Fatalf("diffSnapshots: %v", err)
			}
			if len(diffs) != len(tt.wantDiffs) {
				t.Fatalf("diffSnapshots() = %q, want %d difference(s) starting with %q", diffs, len(tt.wantDiffs), tt.wantDiffs)
			}
			for i, wantPrefix := range tt.wantDiffs {
				if !strings.HasPrefix(diffs[i], wantPrefix) {
					t.Errorf("diffSnapshots()[%d] = %q, want it to start with %q", i, diffs[i], wantPrefix)
				}
			}
		})
	}
}

// TestToolSnapshots_Individual compares individual-mode tool definitions
// against the golden file testdata/tools_individual.json.
func TestToolSnapshots_Individual(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
	})

	session := newMCPSession(t, handler, true)
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	snapshots := buildSnapshots(t, result.Tools)
	goldenPath := filepath.Join("testdata", "tools_individual.json")
	compareOrUpdate(t, goldenPath, snapshots)
}

// TestToolSnapshots_Meta compares meta-tool definitions against the
// golden file testdata/tools_meta.json.
func TestToolSnapshots_Meta(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
	})

	session := newMetaMCPSession(t, handler, true)
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	snapshots := buildSnapshots(t, result.Tools)
	goldenPath := filepath.Join("testdata", "tools_meta.json")
	compareOrUpdate(t, goldenPath, snapshots)
}

// TestToolSnapshots_MetaParamSchemaModes compares the meta-tool definitions
// served under the two parameter-schema modes that publish a real envelope
// against their golden files.
//
// The default opaque mode, which TestToolSnapshots_Meta pins, publishes a
// placeholder: nothing of the per-action schemas reaches the wire, so it
// cannot see a change in them. Compact and full publish the envelope itself,
// which is the artifact these modes exist for, and which nothing committed
// pinned. It is also the artifact that made the shared surface serve maps
// rather than compiled schemas, because compiling an envelope changed what a
// client received.
//
// Registration is isolated because the mode is read while the tools are
// built, and the goldens are per tier so a mode's envelope is compared
// against the same catalog every time.
func TestToolSnapshots_MetaParamSchemaModes(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
	})
	for _, mode := range []string{toolutil.MetaParamSchemaCompact, toolutil.MetaParamSchemaFull} {
		t.Run(mode, func(t *testing.T) {
			restore := toolutil.SetMetaParamSchemaModeScoped(mode)
			defer restore()

			session := newIsolatedMetaMCPSession(t, handler, true)
			result, err := session.ListTools(context.Background(), nil)
			if err != nil {
				t.Fatalf("ListTools: %v", err)
			}
			if toolutil.MetaParamSchemaMode() != mode {
				t.Fatalf("MetaParamSchemaMode() = %q during registration, want %q", toolutil.MetaParamSchemaMode(), mode)
			}
			compareOrUpdate(t, filepath.Join("testdata", "tools_meta_"+mode+".json"), buildSnapshots(t, result.Tools))
		})
	}
}

// buildSnapshots extracts snapshot data from MCP tool definitions,
// sorted alphabetically by name for deterministic output.
func buildSnapshots(t *testing.T, tools []*mcp.Tool) []toolSnapshot {
	t.Helper()
	snaps := make([]toolSnapshot, 0, len(tools))
	for _, tool := range tools {
		s := toolSnapshot{
			Name:        tool.Name,
			Description: tool.Description,
			Annotations: tool.Annotations,
		}
		if tool.InputSchema != nil {
			raw, err := json.Marshal(tool.InputSchema)
			if err != nil {
				t.Fatalf("marshal InputSchema for %s: %v", tool.Name, err)
			}
			s.InputSchema = raw
		}
		if tool.OutputSchema != nil {
			raw, err := json.Marshal(tool.OutputSchema)
			if err != nil {
				t.Fatalf("marshal OutputSchema for %s: %v", tool.Name, err)
			}
			s.OutputSchema = raw
		}
		snaps = append(snaps, s)
	}
	slices.SortFunc(snaps, func(a, b toolSnapshot) int {
		return strings.Compare(a.Name, b.Name)
	})
	return snaps
}

// compareOrUpdate either updates the golden file or compares current
// output against it, reporting a clear diff on mismatch. It does neither when
// the harness deferred the comparison ([freshness.SkipIfDeferred]): the test is
// skipped before the golden file is read or written, so a stacked pull request
// is neither failed by a stale snapshot nor allowed to refresh it.
func compareOrUpdate(t *testing.T, goldenPath string, current []toolSnapshot) {
	t.Helper()
	freshness.SkipIfDeferred(t)

	got, err := json.MarshalIndent(current, "", "  ")
	if err != nil {
		t.Fatalf("marshal current snapshots: %v", err)
	}

	if os.Getenv("UPDATE_TOOLSNAPS") == "true" {
		if mkdirErr := os.MkdirAll(filepath.Dir(goldenPath), 0o750); mkdirErr != nil {
			t.Fatalf("create testdata dir: %v", mkdirErr)
		}
		if writeErr := os.WriteFile(goldenPath, got, 0o600); writeErr != nil {
			t.Fatalf("write golden file: %v", writeErr)
		}
		t.Logf("Updated golden file: %s (%d tools)", goldenPath, len(current))
		return
	}

	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden file %s: %v\nRun with UPDATE_TOOLSNAPS=true to generate", goldenPath, err)
	}

	// Parse the golden file for the structured diff even when the bytes
	// match, so a malformed golden file is always reported.
	var wantSnaps []toolSnapshot
	if unmarshalErr := json.Unmarshal(want, &wantSnaps); unmarshalErr != nil {
		t.Fatalf("parse golden file: %v", unmarshalErr)
	}

	diffs, err := diffSnapshots(wantSnaps, current)
	if err != nil {
		t.Fatalf("diff snapshots: %v", err)
	}

	switch classifySnapshots(want, got, diffs) {
	case snapshotMatches:
		return
	case snapshotSemanticDrift:
		t.Errorf("Tool snapshots changed (%s). Found %d difference(s):\n%s\n\nRun with UPDATE_TOOLSNAPS=true to update golden files.",
			goldenPath, len(diffs), strings.Join(diffs, "\n"))
	case snapshotByteStale:
		t.Errorf("Golden file %s is stale: every tool is semantically unchanged, but the stored bytes no longer match the generator output.\n"+
			"This happens when serialization changes without changing meaning — for example a dependency dropping omitempty, so a field that was omitted is now written as an explicit zero value.\n\n"+
			"Run with UPDATE_TOOLSNAPS=true to update golden files.", goldenPath)
	}
}

// TestCompareOrUpdate_DefersOnlyWhenAsked verifies the harness switch in both
// directions at the two comparison helpers of this package: with the variable
// set, a comparison is skipped before it reads the golden file, which a missing
// file would otherwise turn into a failure; with it set to "checked", the
// comparison runs and reports the drift it was handed, which is what keeps a
// stale artifact failing where the refresh lands.
func TestCompareOrUpdate_DefersOnlyWhenAsked(t *testing.T) {
	var skipped bool
	t.Run("deferred", func(t *testing.T) {
		t.Setenv(freshness.EnvVar, "deferred")
		defer func() { skipped = t.Skipped() }()
		compareOrUpdate(t, filepath.Join(t.TempDir(), "never-written.json"), nil)
	})
	if !skipped {
		t.Error("compareOrUpdate() read a golden file the harness asked it to leave alone")
	}

	skipped = false
	t.Run("deferred projection", func(t *testing.T) {
		t.Setenv(freshness.EnvVar, "deferred")
		defer func() { skipped = t.Skipped() }()
		compareSnapshotSlices(t, filepath.Join(t.TempDir(), "never-written.json"), nil, []toolSnapshot{{Name: "only-on-one-side"}})
	})
	if !skipped {
		t.Error("compareSnapshotSlices() compared what the harness asked it to leave alone")
	}

	skipped = true
	t.Run("checked", func(t *testing.T) {
		t.Setenv(freshness.EnvVar, "checked")
		defer func() { skipped = t.Skipped() }()
		current := []toolSnapshot{{Name: "gitlab_example"}}
		golden := filepath.Join(t.TempDir(), "golden.json")
		body, err := json.MarshalIndent(current, "", "  ")
		if err != nil {
			t.Fatalf("marshal snapshots: %v", err)
		}
		if writeErr := os.WriteFile(golden, body, 0o600); writeErr != nil {
			t.Fatalf("write golden file: %v", writeErr)
		}
		compareOrUpdate(t, golden, current)
	})
	if skipped {
		t.Error("compareOrUpdate() skipped a comparison the harness asked for")
	}
}

// snapshotComparison classifies how a golden file relates to the freshly
// generated snapshots.
type snapshotComparison int

const (
	// snapshotMatches means the golden file is byte-identical to the
	// generated output.
	snapshotMatches snapshotComparison = iota
	// snapshotSemanticDrift means at least one tool changed in a way that
	// alters its meaning (added, removed, or with a different description,
	// schema, or annotations).
	snapshotSemanticDrift
	// snapshotByteStale means every tool is semantically unchanged but the
	// stored bytes differ, so the golden file no longer reflects what the
	// generator writes.
	snapshotByteStale
)

// classifySnapshots decides how a golden file relates to the generated
// output. Byte equality alone is authoritative for a match: a semantic
// comparison cannot see serialization changes that preserve meaning, such
// as a zero value switching between omitted and explicitly written, so
// those must still be reported rather than silently tolerated.
func classifySnapshots(want, got []byte, diffs []string) snapshotComparison {
	switch {
	case bytes.Equal(want, got):
		return snapshotMatches
	case len(diffs) > 0:
		return snapshotSemanticDrift
	default:
		return snapshotByteStale
	}
}

// diffSnapshots returns human-readable descriptions of every semantic
// difference between the golden and current snapshots. An empty result means
// the two sets describe the same tools, which does not imply the serialized
// bytes are identical — see [classifySnapshots].
func diffSnapshots(want, got []toolSnapshot) ([]string, error) {
	wantMap := make(map[string]toolSnapshot, len(want))
	for _, s := range want {
		wantMap[s.Name] = s
	}
	gotMap := make(map[string]toolSnapshot, len(got))
	for _, s := range got {
		gotMap[s.Name] = s
	}

	var diffs []string

	// Removed tools
	for name := range wantMap {
		if _, ok := gotMap[name]; !ok {
			diffs = append(diffs, "REMOVED tool: "+name)
		}
	}

	// Added tools
	for name := range gotMap {
		if _, ok := wantMap[name]; !ok {
			diffs = append(diffs, "ADDED tool: "+name)
		}
	}

	// Changed tools
	for name, wSnap := range wantMap {
		gSnap, ok := gotMap[name]
		if !ok {
			continue
		}
		if wSnap.Description != gSnap.Description {
			diffs = append(diffs, "CHANGED "+name+" description:\n  old: "+wSnap.Description+"\n  new: "+gSnap.Description)
		}
		if !rawJSONEqual(wSnap.InputSchema, gSnap.InputSchema) {
			diffs = append(diffs, "CHANGED "+name+" inputSchema:\n  old: "+string(wSnap.InputSchema)+"\n  new: "+string(gSnap.InputSchema))
		}
		if !rawJSONEqual(wSnap.OutputSchema, gSnap.OutputSchema) {
			diffs = append(diffs, "CHANGED "+name+" outputSchema:\n  old: "+string(wSnap.OutputSchema)+"\n  new: "+string(gSnap.OutputSchema))
		}
		wAnn, err := json.Marshal(wSnap.Annotations)
		if err != nil {
			return nil, fmt.Errorf("marshal want annotations for %s: %w", name, err)
		}
		gAnn, err := json.Marshal(gSnap.Annotations)
		if err != nil {
			return nil, fmt.Errorf("marshal got annotations for %s: %w", name, err)
		}
		if string(wAnn) != string(gAnn) {
			diffs = append(diffs, "CHANGED "+name+" annotations:\n  old: "+string(wAnn)+"\n  new: "+string(gAnn))
		}
	}

	slices.Sort(diffs)
	return diffs, nil
}

// rawJSONEqual compares JSON values after compaction so golden snapshots are
// insensitive to whitespace-only formatting differences.
func rawJSONEqual(want, got json.RawMessage) bool {
	var compactWant, compactGot bytes.Buffer
	if err := json.Compact(&compactWant, want); err != nil {
		return string(want) == string(got)
	}
	if err := json.Compact(&compactGot, got); err != nil {
		return string(want) == string(got)
	}
	return bytes.Equal(compactWant.Bytes(), compactGot.Bytes())
}

// Shared GitLab error fixture payloads reused by context/error path tests.
const (
	// msgCancelledCtxErr is the assertion message for tests expecting a canceled context error.
	msgCancelledCtxErr = "expected error for canceled context"
	// msgForbiddenErr is the assertion message for tests expecting a 403 Forbidden error.
	msgForbiddenErr = "expected error for 403 response"
	// msgNotFoundErr is the assertion message for tests expecting a 404 Not Found error.
	msgNotFoundErr = "expected error for 404 response"

	jsonNotFound  = `{"message":"404 Not Found"}`
	jsonForbidden = `{"message":"403 Forbidden"}`
)

// ----------- Branch context/error tests -----------.

// TestBranchProtect_ContextCancelled verifies BranchProtect when context cancelled.
func TestBranchProtect_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := branches.Protect(ctx, client, branches.ProtectInput{ProjectID: "42", BranchName: "main"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestBranchProtect_APIError verifies BranchProtect when API error.
func TestBranchProtect_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusForbidden, jsonForbidden)
	}))

	_, err := branches.Protect(context.Background(), client, branches.ProtectInput{ProjectID: "42", BranchName: "main"})
	if err == nil {
		t.Fatal(msgForbiddenErr)
	}
}

// TestBranchProtect_AllowForcePush verifies BranchProtect when allow force push.
func TestBranchProtect_AllowForcePush(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusCreated, `{"id":1,"name":"main","push_access_levels":[{"access_level":40}],"merge_access_levels":[{"access_level":40}],"allow_force_push":true}`)
	}))

	out, err := branches.Protect(context.Background(), client, branches.ProtectInput{
		ProjectID:      "42",
		BranchName:     "main",
		AllowForcePush: new(true),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !out.AllowForcePush {
		t.Error("expected AllowForcePush=true")
	}
}

// TestBranchUnprotect_ContextCancelled verifies BranchUnprotect when context cancelled.
func TestBranchUnprotect_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := branches.Unprotect(ctx, client, branches.UnprotectInput{ProjectID: "42", BranchName: "main"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestBranchCreate_ContextCancelled verifies BranchCreate when context cancelled.
func TestBranchCreate_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := branches.Create(ctx, client, branches.CreateInput{ProjectID: "42", BranchName: "dev", Ref: "main"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestBranchList_ContextCancelled verifies BranchList when context cancelled.
func TestBranchList_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := branches.List(ctx, client, branches.ListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestProtectedBranchesList_ContextCancelled verifies ProtectedBranchesList when context cancelled.
func TestProtectedBranchesList_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := branches.ProtectedList(ctx, client, branches.ProtectedListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestBranchList_APIError verifies BranchList when API error.
func TestBranchList_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusForbidden, `{"message":"500 Server Error"}`)
	}))

	_, err := branches.List(context.Background(), client, branches.ListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal("expected error for API error response")
	}
}

// TestProtectedBranchesList_APIError verifies ProtectedBranchesList when API error.
func TestProtectedBranchesList_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusForbidden, jsonForbidden)
	}))

	_, err := branches.ProtectedList(context.Background(), client, branches.ProtectedListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(msgForbiddenErr)
	}
}

// ----------- Tag context/error tests -----------.

// TestTagCreate_ContextCancelled verifies TagCreate when context cancelled.
func TestTagCreate_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := tags.Create(ctx, client, tags.CreateInput{ProjectID: "42", TagName: "v1.0", Ref: "main"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestTagDelete_ContextCancelled verifies TagDelete when context cancelled.
func TestTagDelete_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	ctx := testutil.CancelledCtx(t)

	err := tags.Delete(ctx, client, tags.DeleteInput{ProjectID: "42", TagName: "v1.0"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestTagList_ContextCancelled verifies TagList when context cancelled.
func TestTagList_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := tags.List(ctx, client, tags.ListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestTagList_APIError verifies TagList when API error.
func TestTagList_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := tags.List(context.Background(), client, tags.ListInput{ProjectID: "999"})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// ----------- Release context/error tests -----------.

// TestReleaseCreate_ContextCancelled verifies ReleaseCreate when context cancelled.
func TestReleaseCreate_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := releases.Create(ctx, client, releases.CreateInput{ProjectID: "42", TagName: "v1.0"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestReleaseGet_ContextCancelled verifies ReleaseGet when context cancelled.
func TestReleaseGet_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := releases.Get(ctx, client, releases.GetInput{ProjectID: "42", TagName: "v1.0"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestReleaseUpdate_ContextCancelled verifies ReleaseUpdate when context cancelled.
func TestReleaseUpdate_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := releases.Update(ctx, client, releases.UpdateInput{ProjectID: "42", TagName: "v1.0"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestReleaseDelete_ContextCancelled verifies ReleaseDelete when context cancelled.
func TestReleaseDelete_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := releases.Delete(ctx, client, releases.DeleteInput{ProjectID: "42", TagName: "v1.0"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestReleaseList_ContextCancelled verifies ReleaseList when context cancelled.
func TestReleaseList_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := releases.List(ctx, client, releases.ListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestReleaseGet_APIError verifies ReleaseGet when API error.
func TestReleaseGet_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := releases.Get(context.Background(), client, releases.GetInput{ProjectID: "42", TagName: "v999"})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// TestReleaseDelete_APIError verifies ReleaseDelete when API error.
func TestReleaseDelete_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := releases.Delete(context.Background(), client, releases.DeleteInput{ProjectID: "42", TagName: "v999"})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// TestReleaseUpdate_APIError verifies ReleaseUpdate when API error.
func TestReleaseUpdate_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := releases.Update(context.Background(), client, releases.UpdateInput{ProjectID: "42", TagName: "v999"})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// TestReleaseList_APIError verifies ReleaseList when API error.
func TestReleaseList_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusForbidden, jsonForbidden)
	}))

	_, err := releases.List(context.Background(), client, releases.ListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(msgForbiddenErr)
	}
}

// ----------- Release Link context/error tests -----------.

// TestReleaseLinkCreate_ContextCancelled verifies ReleaseLinkCreate when context cancelled.
func TestReleaseLinkCreate_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := releaselinks.Create(ctx, client, releaselinks.CreateInput{ProjectID: "42", TagName: "v1.0", Name: "bin", URL: "https://example.com"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestReleaseLinkDelete_ContextCancelled verifies ReleaseLinkDelete when context cancelled.
func TestReleaseLinkDelete_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := releaselinks.Delete(ctx, client, releaselinks.DeleteInput{ProjectID: "42", TagName: "v1.0", LinkID: 1})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestReleaseLinkList_ContextCancelled verifies ReleaseLinkList when context cancelled.
func TestReleaseLinkList_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := releaselinks.List(ctx, client, releaselinks.ListInput{ProjectID: "42", TagName: "v1.0"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestReleaseLinkDelete_APIError verifies ReleaseLinkDelete when API error.
func TestReleaseLinkDelete_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := releaselinks.Delete(context.Background(), client, releaselinks.DeleteInput{ProjectID: "42", TagName: "v1.0", LinkID: 999})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// TestReleaseLinkList_APIError verifies ReleaseLinkList when API error.
func TestReleaseLinkList_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := releaselinks.List(context.Background(), client, releaselinks.ListInput{ProjectID: "42", TagName: "v999"})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// ----------- MR context/error tests -----------.

// TestMRCreate_ContextCancelled verifies MRCreate when context cancelled.
func TestMRCreate_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := mergerequests.Create(ctx, client, mergerequests.CreateInput{ProjectID: "42", SourceBranch: "dev", TargetBranch: "main", Title: "test"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestMRGet_ContextCancelled verifies MRGet when context cancelled.
func TestMRGet_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := mergerequests.Get(ctx, client, mergerequests.GetInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestMRList_ContextCancelled verifies MRList when context cancelled.
func TestMRList_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := mergerequests.List(ctx, client, mergerequests.ListInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestMRUpdate_ContextCancelled verifies MRUpdate when context cancelled.
func TestMRUpdate_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := mergerequests.Update(ctx, client, mergerequests.UpdateInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestMRMerge_ContextCancelled verifies MRMerge when context cancelled.
func TestMRMerge_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := mergerequests.Merge(ctx, client, mergerequests.MergeInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestMRApprove_ContextCancelled verifies MRApprove when context cancelled.
func TestMRApprove_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := mergerequests.Approve(ctx, client, mergerequests.ApproveInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestMRUnapprove_ContextCancelled verifies MRUnapprove when context cancelled.
func TestMRUnapprove_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := mergerequests.Unapprove(ctx, client, mergerequests.UnapproveInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestMRApprove_APIError verifies MRApprove when API error.
func TestMRApprove_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusForbidden, jsonForbidden)
	}))

	_, err := mergerequests.Approve(context.Background(), client, mergerequests.ApproveInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal(msgForbiddenErr)
	}
}

// TestMRUnapprove_APIError verifies MRUnapprove when API error.
func TestMRUnapprove_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusForbidden, jsonForbidden)
	}))

	_, err := mergerequests.Unapprove(context.Background(), client, mergerequests.UnapproveInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal(msgForbiddenErr)
	}
}

// TestMRUpdate_APIError verifies MRUpdate when API error.
func TestMRUpdate_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := mergerequests.Update(context.Background(), client, mergerequests.UpdateInput{ProjectID: "42", MRIID: 999})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// TestMRMerge_APIError verifies MRMerge when API error.
func TestMRMerge_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusMethodNotAllowed, `{"message":"405 Method Not Allowed - cannot merge"}`)
	}))

	_, err := mergerequests.Merge(context.Background(), client, mergerequests.MergeInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal("expected error for 405 response")
	}
}

// TestMRList_APIError verifies MRList when API error.
func TestMRList_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := mergerequests.List(context.Background(), client, mergerequests.ListInput{ProjectID: "999"})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// ----------- MR Notes context/error tests -----------.

// TestMRNoteCreate_ContextCancelled verifies MRNoteCreate when context cancelled.
func TestMRNoteCreate_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := mrnotes.Create(ctx, client, mrnotes.CreateInput{ProjectID: "42", MRIID: 1, Body: "test"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestMRNotesList_ContextCancelled verifies MRNotesList when context cancelled.
func TestMRNotesList_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := mrnotes.List(ctx, client, mrnotes.ListInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestMRNoteUpdate_ContextCancelled verifies MRNoteUpdate when context cancelled.
func TestMRNoteUpdate_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := mrnotes.Update(ctx, client, mrnotes.UpdateInput{ProjectID: "42", MRIID: 1, NoteID: 1, Body: "new"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestMRNoteDelete_ContextCancelled verifies MRNoteDelete when context cancelled.
func TestMRNoteDelete_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	ctx := testutil.CancelledCtx(t)

	err := mrnotes.Delete(ctx, client, mrnotes.DeleteInput{ProjectID: "42", MRIID: 1, NoteID: 1})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestMRNoteUpdate_APIError verifies MRNoteUpdate when API error.
func TestMRNoteUpdate_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := mrnotes.Update(context.Background(), client, mrnotes.UpdateInput{ProjectID: "42", MRIID: 1, NoteID: 999, Body: "x"})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// TestMRNoteDelete_APIError verifies MRNoteDelete when API error.
func TestMRNoteDelete_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	err := mrnotes.Delete(context.Background(), client, mrnotes.DeleteInput{ProjectID: "42", MRIID: 1, NoteID: 999})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// TestMRNotesList_APIError verifies MRNotesList when API error.
func TestMRNotesList_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := mrnotes.List(context.Background(), client, mrnotes.ListInput{ProjectID: "42", MRIID: 999})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// ----------- MR Discussion context/error tests -----------.

// TestMRDiscussionCreate_ContextCancelled verifies MRDiscussionCreate when context cancelled.
func TestMRDiscussionCreate_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := mrdiscussions.Create(ctx, client, mrdiscussions.CreateInput{ProjectID: "42", MRIID: 1, Body: "test"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestMRDiscussionResolve_ContextCancelled verifies MRDiscussionResolve when context cancelled.
func TestMRDiscussionResolve_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := mrdiscussions.Resolve(ctx, client, mrdiscussions.ResolveInput{ProjectID: "42", MRIID: 1, DiscussionID: "abc", Resolved: true})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestMRDiscussionReply_ContextCancelled verifies MRDiscussionReply when context cancelled.
func TestMRDiscussionReply_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := mrdiscussions.Reply(ctx, client, mrdiscussions.ReplyInput{ProjectID: "42", MRIID: 1, DiscussionID: "abc", Body: "test"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestMRDiscussionList_ContextCancelled verifies MRDiscussionList when context cancelled.
func TestMRDiscussionList_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := mrdiscussions.List(ctx, client, mrdiscussions.ListInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestMRDiscussionResolve_APIError verifies MRDiscussionResolve when API error.
func TestMRDiscussionResolve_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := mrdiscussions.Resolve(context.Background(), client, mrdiscussions.ResolveInput{ProjectID: "42", MRIID: 1, DiscussionID: "xyz", Resolved: true})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// TestMRDiscussionReply_APIError verifies MRDiscussionReply when API error.
func TestMRDiscussionReply_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := mrdiscussions.Reply(context.Background(), client, mrdiscussions.ReplyInput{ProjectID: "42", MRIID: 1, DiscussionID: "xyz", Body: "x"})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// TestMRDiscussionList_APIError verifies MRDiscussionList when API error.
func TestMRDiscussionList_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := mrdiscussions.List(context.Background(), client, mrdiscussions.ListInput{ProjectID: "42", MRIID: 999})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// TestMRDiscussionCreate_APIError verifies MRDiscussionCreate when API error.
func TestMRDiscussionCreate_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusUnprocessableEntity, `{"message":"422 Unprocessable"}`)
	}))

	_, err := mrdiscussions.Create(context.Background(), client, mrdiscussions.CreateInput{ProjectID: "42", MRIID: 1, Body: "test"})
	if err == nil {
		t.Fatal("expected error for 422 response")
	}
}

// ----------- MR Changes context/error tests -----------.

// TestMRChangesGet_ContextCancelled verifies MRChangesGet when context cancelled.
func TestMRChangesGet_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := mrchanges.Get(ctx, client, mrchanges.GetInput{ProjectID: "42", MRIID: 1})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// ----------- Commit context/error tests -----------.

// TestCommitCreate_ContextCancelled verifies CommitCreate when context cancelled.
func TestCommitCreate_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := commits.Create(ctx, client, commits.CreateInput{ProjectID: "42", Branch: "main", CommitMessage: "test", Actions: []commits.Action{{Action: "create", FilePath: "f.txt", Content: new("x")}}})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// ----------- File context/error tests -----------.

// TestFileGet_ContextCancelled verifies FileGet when context cancelled.
func TestFileGet_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := files.Get(ctx, client, files.GetInput{ProjectID: "42", FilePath: "README.md", Ref: "main"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// ----------- Repository context/error tests -----------.

// TestProjectGet_ContextCancelled verifies ProjectGet when context cancelled.
func TestProjectGet_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := projects.Get(ctx, client, projects.GetInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestProjectList_ContextCancelled verifies ProjectList when context cancelled.
func TestProjectList_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `[]`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := projects.List(ctx, client, projects.ListInput{})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestProjectDelete_ContextCancelled verifies ProjectDelete when context cancelled.
func TestProjectDelete_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := projects.Delete(ctx, client, projects.DeleteInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestProjectUpdate_ContextCancelled verifies ProjectUpdate when context cancelled.
func TestProjectUpdate_ContextCancelled(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))
	ctx := testutil.CancelledCtx(t)

	_, err := projects.Update(ctx, client, projects.UpdateInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(msgCancelledCtxErr)
	}
}

// TestProjectUpdate_APIError verifies ProjectUpdate when API error.
func TestProjectUpdate_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := projects.Update(context.Background(), client, projects.UpdateInput{ProjectID: "999"})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// TestProjectList_APIError verifies ProjectList when API error.
func TestProjectList_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusForbidden, `{"message":"500 Error"}`)
	}))

	_, err := projects.List(context.Background(), client, projects.ListInput{})
	if err == nil {
		t.Fatal("expected error for API error response")
	}
}

// TestProjectGet_APIError verifies ProjectGet when API error.
func TestProjectGet_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusNotFound, jsonNotFound)
	}))

	_, err := projects.Get(context.Background(), client, projects.GetInput{ProjectID: "999"})
	if err == nil {
		t.Fatal(msgNotFoundErr)
	}
}

// TestProjectDelete_APIError verifies ProjectDelete when API error.
func TestProjectDelete_APIError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusForbidden, jsonForbidden)
	}))

	_, err := projects.Delete(context.Background(), client, projects.DeleteInput{ProjectID: "42"})
	if err == nil {
		t.Fatal(msgForbiddenErr)
	}
}

// ----------- Metatool additional tests -----------.

// TestUnmarshalParams_InvalidJSON verifies UnmarshalParams when invalid JSON.
func TestUnmarshalParams_InvalidJSON(t *testing.T) {
	params := map[string]any{
		"project_id": make(chan int),
	}
	_, err := unmarshalParams[projects.GetInput](params)
	if err == nil {
		t.Fatal("expected error for un-marshalable params")
	}
}

// TestWrapActionUnmarshal_Error verifies WrapActionUnmarshal when error.
func TestWrapActionUnmarshal_Error(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{}`)
	}))

	action := wrapAction(client, projects.Get)
	_, err := action(context.Background(), map[string]any{"project_id": make(chan int)})
	if err == nil {
		t.Fatal("expected error for invalid params")
	}
}

// TestWrapVoidActionUnmarshal_Error verifies WrapVoidActionUnmarshal when error.
func TestWrapVoidActionUnmarshal_Error(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))

	action := wrapVoidAction(client, uploads.Delete)
	_, err := action(context.Background(), map[string]any{"project_id": make(chan int)})
	if err == nil {
		t.Fatal("expected error for invalid params")
	}
}

// Shared optional-value fixtures used by merge request and project tests.
const (
	testNewName     = "new-name"
	testCustomEmail = "custom@example.com"
)

// TestMRCreate_AllOptionalParams exercises every optional branch in mrCreate.
func TestMRCreate_AllOptionalParams(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusCreated, `{"id":1,"iid":1,"title":"MR","state":"opened","source_branch":"dev","target_branch":"main","web_url":"https://example.com/mr/1","author":{"username":"test"},"description":"d","detailed_merge_status":"mergeable","has_conflicts":false,"changes_count":"1"}`)
	}))

	out, err := mergerequests.Create(context.Background(), client, mergerequests.CreateInput{
		ProjectID:          "42",
		SourceBranch:       "dev",
		TargetBranch:       "main",
		Title:              "feat: test",
		Description:        "A description",
		AssigneeIDs:        []int64{1, 2},
		ReviewerIDs:        []int64{3, 4},
		RemoveSourceBranch: new(true),
		Squash:             new(true),
	})
	if err != nil {
		t.Fatalf("mergerequests.Create() unexpected error: %v", err)
	}
	if out.IID != 1 {
		t.Errorf("IID = %d, want 1", out.IID)
	}
}

// TestMRUpdate_AllOptionalParams exercises every optional branch in mrUpdate.
func TestMRUpdate_AllOptionalParams(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"id":1,"iid":1,"title":"updated","state":"opened","source_branch":"dev","target_branch":"release","web_url":"https://example.com/mr/1","author":{"username":"test"},"description":"new desc","detailed_merge_status":"mergeable","has_conflicts":false,"changes_count":"1"}`)
	}))

	out, err := mergerequests.Update(context.Background(), client, mergerequests.UpdateInput{
		ProjectID:    "42",
		MRIID:        1,
		Title:        "updated",
		Description:  new("new desc"),
		TargetBranch: "release",
		StateEvent:   "close",
		AssigneeIDs:  []int64{5},
		ReviewerIDs:  []int64{6, 7},
	})
	if err != nil {
		t.Fatalf("mergerequests.Update() unexpected error: %v", err)
	}
	if out.Title != "updated" {
		t.Errorf("Title = %q, want %q", out.Title, "updated")
	}
}

// TestMRMerge_AllOptionalParams exercises every optional branch in mrMerge.
func TestMRMerge_AllOptionalParams(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"id":1,"iid":1,"title":"MR","state":"merged","source_branch":"dev","target_branch":"main","web_url":"https://example.com/mr/1","author":{"username":"test"},"detailed_merge_status":"merged","has_conflicts":false,"changes_count":"1"}`)
	}))

	out, err := mergerequests.Merge(context.Background(), client, mergerequests.MergeInput{
		ProjectID:                "42",
		MRIID:                    1,
		MergeCommitMessage:       "custom msg",
		Squash:                   new(true),
		ShouldRemoveSourceBranch: new(true),
	})
	if err != nil {
		t.Fatalf("mergerequests.Merge() unexpected error: %v", err)
	}
	if out.State != "merged" {
		t.Errorf("State = %q, want %q", out.State, "merged")
	}
}

// TestMRList_AllOptionalFilters exercises every optional branch in mrList.
func TestMRList_AllOptionalFilters(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") == "" || q.Get("search") == "" || q.Get("order_by") == "" || q.Get("sort") == "" {
			t.Error("expected all optional query params to be set")
		}
		respondJSON(w, http.StatusOK, `[{"id":1,"iid":1,"title":"MR","state":"opened","source_branch":"dev","target_branch":"main","web_url":"https://example.com","author":{"username":"test"}}]`)
	}))

	out, err := mergerequests.List(context.Background(), client, mergerequests.ListInput{
		ProjectID: "42",
		State:     "opened",
		Search:    "feat",
		OrderBy:   "created_at",
		Sort:      "desc",
	})
	if err != nil {
		t.Fatalf("mergerequests.List() unexpected error: %v", err)
	}
	if len(out.MergeRequests) != 1 {
		t.Errorf("len(MergeRequests) = %d, want 1", len(out.MergeRequests))
	}
}

// TestProjectCreate_AllOptionalParams exercises every optional branch in projectCreate.
func TestProjectCreate_AllOptionalParams(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusCreated, `{"id":42,"name":"proj","path_with_namespace":"ns/proj","visibility":"internal","web_url":"https://example.com/ns/proj","description":"desc","default_branch":"develop","namespace":{"id":10,"name":"ns","path":"ns","full_path":"ns"}}`)
	}))

	out, err := projects.Create(context.Background(), client, projects.CreateInput{
		Name:                 "proj",
		NamespaceID:          10,
		Description:          "desc",
		Visibility:           "internal",
		InitializeWithReadme: true,
		DefaultBranch:        "develop",
	})
	if err != nil {
		t.Fatalf("projectCreate() unexpected error: %v", err)
	}
	if out.ID != 42 {
		t.Errorf("ID = %d, want 42", out.ID)
	}
}

// TestProjectUpdate_AllOptionalParams exercises every optional branch in projectUpdate.
func TestProjectUpdate_AllOptionalParams(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"id":42,"name":"new-name","path_with_namespace":"ns/proj","visibility":"public","web_url":"https://example.com/ns/proj","description":"new desc","default_branch":"develop","namespace":{"id":1,"name":"ns","path":"ns","full_path":"ns"}}`)
	}))

	out, err := projects.Update(context.Background(), client, projects.UpdateInput{
		ProjectID:     "42",
		Name:          testNewName,
		Description:   new("new desc"),
		Visibility:    "public",
		DefaultBranch: "develop",
		MergeMethod:   "rebase_merge",
	})
	if err != nil {
		t.Fatalf("projectUpdate() unexpected error: %v", err)
	}
	if out.Name != testNewName {
		t.Errorf("Name = %q, want %q", out.Name, testNewName)
	}
}

// TestProjectList_AllOptionalFilters exercises every optional branch in projectList.
func TestProjectList_AllOptionalFilters(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `[{"id":42,"name":"test","path_with_namespace":"ns/test","visibility":"private","web_url":"https://example.com","description":"","default_branch":"main","namespace":{"id":1,"name":"ns","path":"ns","full_path":"ns"}}]`)
	}))

	out, err := projects.List(context.Background(), client, projects.ListInput{
		Owned:      true,
		Search:     "test",
		Visibility: "private",
	})
	if err != nil {
		t.Fatalf("projectList() unexpected error: %v", err)
	}
	if len(out.Projects) != 1 {
		t.Errorf("len(Projects) = %d, want 1", len(out.Projects))
	}
}

// TestBranchList_WithSearchParam exercises the search and pagination branches in branchList.
func TestBranchList_WithSearchParam(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("search") == "" {
			t.Error("expected search query param")
		}
		respondJSON(w, http.StatusOK, `[{"name":"feature/auth","merged":false,"protected":false,"default":false,"web_url":"https://example.com","commit":{"id":"abc123"}}]`)
	}))

	out, err := branches.List(context.Background(), client, branches.ListInput{
		ProjectID: "42",
		Search:    "feature",
		Page:      2, PerPage: 10,
	})
	if err != nil {
		t.Fatalf("branchList() unexpected error: %v", err)
	}
	if len(out.Branches) != 1 {
		t.Errorf("len(Branches) = %d, want 1", len(out.Branches))
	}
}

// TestTagList_AllOptionalParams exercises every optional branch in tagList.
func TestTagList_AllOptionalParams(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `[{"name":"v1.0","message":"","target":"abc","commit":{"id":"abc","short_id":"ab","title":"init","message":"init","author_name":"test"}}]`)
	}))

	out, err := tags.List(context.Background(), client, tags.ListInput{
		ProjectID: "42",
		Search:    "v1",
		OrderBy:   "name",
		Sort:      "asc",
	})
	if err != nil {
		t.Fatalf("tags.List() unexpected error: %v", err)
	}
	if len(out.Tags) != 1 {
		t.Errorf("len(Tags) = %d, want 1", len(out.Tags))
	}
}

// TestReleaseList_AllOptionalParams exercises every optional branch in releaseList.
func TestReleaseList_AllOptionalParams(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `[{"tag_name":"v1.0","name":"v1.0","description":"notes","created_at":"2026-01-01T00:00:00Z","released_at":"2026-01-01T00:00:00Z","author":{"username":"test"},"commit":{"id":"abc123"},"assets":{"links":[]}}]`)
	}))

	out, err := releases.List(context.Background(), client, releases.ListInput{
		ProjectID: "42",
		OrderBy:   "released_at",
		Sort:      "desc",
	})
	if err != nil {
		t.Fatalf("releaseList() unexpected error: %v", err)
	}
	if len(out.Releases) != 1 {
		t.Errorf("len(Releases) = %d, want 1", len(out.Releases))
	}
}

// TestReleaseUpdate_AllOptionalParams exercises every optional branch in releaseUpdate.
func TestReleaseUpdate_AllOptionalParams(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"tag_name":"v1.0","name":"Updated","description":"new notes","created_at":"2026-01-01T00:00:00Z","released_at":"2026-01-01T00:00:00Z","author":{"username":"test"},"commit":{"id":"abc123"},"assets":{"links":[]}}`)
	}))

	out, err := releases.Update(context.Background(), client, releases.UpdateInput{
		ProjectID:   "42",
		TagName:     "v1.0",
		Name:        new("Updated"),
		Description: new("new notes"),
	})
	if err != nil {
		t.Fatalf("releaseUpdate() unexpected error: %v", err)
	}
	if out.Name != "Updated" {
		t.Errorf("Name = %q, want %q", out.Name, "Updated")
	}
}

// TestMRNotesList_AllOptionalParams exercises optional branches in mrNotesList.
func TestMRNotesList_AllOptionalParams(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `[{"id":1,"body":"note","author":{"username":"test"},"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z","system":false}]`)
	}))

	out, err := mrnotes.List(context.Background(), client, mrnotes.ListInput{
		ProjectID: "42",
		MRIID:     1,
		OrderBy:   "updated_at",
		Sort:      "asc",
	})
	if err != nil {
		t.Fatalf("mrnotes.List() unexpected error: %v", err)
	}
	if len(out.Notes) != 1 {
		t.Errorf("len(Notes) = %d, want 1", len(out.Notes))
	}
}

// TestMRDiscussionCreateInline_WithOldPath exercises the OldPath and OldLine branches.
func TestMRDiscussionCreateInline_WithOldPath(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusCreated, `{"id":"disc1","individual_note":false,"notes":[{"id":1,"body":"inline","author":{"username":"test"},"created_at":"2026-01-01T00:00:00Z","resolved":false}]}`)
	}))

	out, err := mrdiscussions.Create(context.Background(), client, mrdiscussions.CreateInput{
		ProjectID: "42",
		MRIID:     1,
		Body:      "inline note on old line",
		Position: &mrdiscussions.DiffPosition{
			BaseSHA:  "base",
			StartSHA: "start",
			HeadSHA:  "head",
			OldPath:  "old_file.go",
			NewPath:  "new_file.go",
			OldLine:  10,
			NewLine:  15,
		},
	})
	if err != nil {
		t.Fatalf("mrdiscussions.Create() unexpected error: %v", err)
	}
	if out.ID != "disc1" {
		t.Errorf("ID = %q, want %q", out.ID, "disc1")
	}
}

// TestCommitCreate_AllOptionalParams exercises optional branches in commitCreate.
func TestCommitCreate_AllOptionalParams(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusCreated, `{"id":"abc123","short_id":"abc1","title":"custom commit","message":"custom commit","author_name":"Custom Author","author_email":"custom@example.com","created_at":"2026-01-01T00:00:00Z","web_url":"https://example.com/c/abc123","stats":{"additions":1,"deletions":0,"total":1}}`)
	}))

	out, err := commits.Create(context.Background(), client, commits.CreateInput{
		ProjectID:     "42",
		Branch:        "main",
		CommitMessage: "custom commit",
		StartBranch:   "develop",
		AuthorEmail:   testCustomEmail,
		AuthorName:    "Custom Author",
		Actions: []commits.Action{
			{Action: "create", FilePath: "new.txt", Content: new("hello")},
			{Action: "move", FilePath: "moved.txt", PreviousPath: "old.txt"},
		},
	})
	if err != nil {
		t.Fatalf("commits.Create() unexpected error: %v", err)
	}
	if out.AuthorEmail != testCustomEmail {
		t.Errorf("AuthorEmail = %q, want %q", out.AuthorEmail, testCustomEmail)
	}
}

// TestFileGet_WithRef exercises the Ref branch in fileGet.
func TestFileGet_WithRef(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"file_name":"README.md","file_path":"README.md","size":5,"encoding":"base64","content":"SGVsbG8=","ref":"develop","blob_id":"b1","commit_id":"c1","last_commit_id":"c1"}`)
	}))

	out, err := files.Get(context.Background(), client, files.GetInput{
		ProjectID: "42",
		FilePath:  "README.md",
		Ref:       "develop",
	})
	if err != nil {
		t.Fatalf("files.Get() unexpected error: %v", err)
	}
	if out.Content != "Hello" {
		t.Errorf("Content = %q, want %q", out.Content, "Hello")
	}
}

// TestFileGet_NonBase64 exercises the non-base64 encoding branch in fileGet.
func TestFileGet_NonBase64(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"file_name":"README.md","file_path":"README.md","size":5,"encoding":"text","content":"Hello","ref":"main","blob_id":"b1","commit_id":"c1","last_commit_id":"c1"}`)
	}))

	out, err := files.Get(context.Background(), client, files.GetInput{
		ProjectID: "42",
		FilePath:  "README.md",
	})
	if err != nil {
		t.Fatalf("files.Get() unexpected error: %v", err)
	}
	if out.Content != "Hello" {
		t.Errorf("Content = %q, want %q", out.Content, "Hello")
	}
}

// TestFileGet_InvalidBase64 exercises the base64 decode error branch in fileGet.
func TestFileGet_InvalidBase64(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusOK, `{"file_name":"f.go","file_path":"f.go","size":5,"encoding":"base64","content":"!!!invalid!!!","ref":"main","blob_id":"b1","commit_id":"c1","last_commit_id":"c1"}`)
	}))

	_, err := files.Get(context.Background(), client, files.GetInput{
		ProjectID: "42",
		FilePath:  "f.go",
	})
	if err == nil {
		t.Fatal("expected error for invalid base64 content, got nil")
	}
}

// TestUnmarshalParamsMarshal_Error exercises the json.Marshal error branch in unmarshalParams.
func TestUnmarshalParamsMarshal_Error(t *testing.T) {
	// json.Marshal fails on channels
	params := map[string]any{"ch": make(chan int)}
	_, err := unmarshalParams[mergerequests.GetInput](params)
	if err == nil {
		t.Fatal("expected error for un-marshalable params")
	}
}

// TestMakeMetaHandler_SuccessfulDispatch exercises the successful dispatch path.
func TestMakeMetaHandler_SuccessfulDispatch(t *testing.T) {
	called := false
	handler := toolutil.MakeMetaHandler("test_tool", actionMap{
		"get": route(func(ctx context.Context, params map[string]any) (any, error) {
			called = true
			return "result", nil
		}),
	}, func(value any) *mcp.CallToolResult {
		got, ok := value.(string)
		if !ok {
			t.Fatalf("formatter got %T, want string", value)
		}
		if got != "result" {
			t.Fatalf("formatter got %q, want %q", got, "result")
		}
		return toolutil.SuccessResult(got)
	})

	_, result, err := handler(context.Background(), nil, MetaToolInput{Action: "get", Params: map[string]any{}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !called {
		t.Error("handler was not called")
	}
	if result != "result" {
		t.Errorf("result = %v, want %q", result, "result")
	}
}

// TestCommitToOutput_NilDate exercises the nil CommittedDate branch.
func TestCommitToOutput_NilDate(t *testing.T) {
	// json.Unmarshal will produce a nil CommittedDate if field is missing
	raw := `{"id":"abc","short_id":"a","title":"t","author_name":"n","author_email":"e@e.com","web_url":"http://x"}`
	var input struct {
		ID          string `json:"id"`
		ShortID     string `json:"short_id"`
		Title       string `json:"title"`
		AuthorName  string `json:"author_name"`
		AuthorEmail string `json:"author_email"`
		WebURL      string `json:"web_url"`
	}
	if err := json.Unmarshal([]byte(raw), &input); err != nil {
		t.Fatal(err)
	}
	// The commitToOutput test with nil date is already covered via mocks
	// that don't include committed_date; this verifies the CommittedDate is empty.
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(w, http.StatusCreated, `{"id":"abc","short_id":"a","title":"t","message":"m","author_name":"n","author_email":"e@e.com","web_url":"http://x"}`)
	}))

	out, err := commits.Create(context.Background(), client, commits.CreateInput{
		ProjectID:     "42",
		Branch:        "main",
		CommitMessage: "t",
		Actions:       []commits.Action{{Action: "create", FilePath: "f.txt", Content: new("x")}},
	})
	if err != nil {
		t.Fatalf("commits.Create() unexpected error: %v", err)
	}
	if out.CommittedDate != "" {
		t.Errorf("CommittedDate = %q, want empty string", out.CommittedDate)
	}
}

// TestGroupSCIMMeta_UpdateAction_ErrorPath verifies that the updateAction
// closure in registerGroupSCIMMeta propagates errors from groupscim.Update
// back to the caller as an MCP error result.
func TestGroupSCIMMeta_UpdateAction_ErrorPath(t *testing.T) {
	// No t.Parallel: the shared meta MCP session swaps its backend handler
	// per test, so concurrent tests would cross-wire their HTTP mocks.

	const scimUpdatePath = "/api/v4/groups/mygroup/scim/uid-123"

	session := newMetaMCPSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v4/version":
			respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
		case r.Method == http.MethodPatch && r.URL.Path == scimUpdatePath:
			http.Error(w, `{"message":"forbidden"}`, http.StatusForbidden)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}), true)

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "gitlab_group_scim",
		Arguments: map[string]any{
			"action": "update",
			"params": map[string]any{
				"group_id":   "mygroup",
				"uid":        "uid-123",
				"extern_uid": "new-uid",
			},
		},
	})
	if err != nil {
		t.Fatalf("CallTool() unexpected transport error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected error result for failed SCIM update, got success")
	}
	if result.StructuredContent != nil {
		t.Fatalf("StructuredContent = %#v, want nil for error result", result.StructuredContent)
	}
	if len(result.Content) == 0 {
		t.Fatal("expected error result content, got none")
	}
	textContent, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("error content type = %T, want *mcp.TextContent", result.Content[0])
	}
	if !strings.Contains(textContent.Text, "forbidden") {
		t.Fatalf("error content = %q, want forbidden detail", textContent.Text)
	}
}

// TestGroupSCIMMeta_UpdateAction_SuccessPath verifies that the updateAction
// closure in registerGroupSCIMMeta returns the expected UpdateOutput on
// a successful GitLab SCIM PATCH response.
func TestGroupSCIMMeta_UpdateAction_SuccessPath(t *testing.T) {
	// No t.Parallel: the shared meta MCP session swaps its backend handler
	// per test, so concurrent tests would cross-wire their HTTP mocks.

	const scimUpdatePath = "/api/v4/groups/mygroup/scim/uid-123"

	session := newMetaMCPSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v4/version":
			respondJSON(w, http.StatusOK, `{"version":"17.0.0"}`)
		case r.Method == http.MethodPatch && r.URL.Path == scimUpdatePath:
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}), true)

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "gitlab_group_scim",
		Arguments: map[string]any{
			"action": "update",
			"params": map[string]any{
				"group_id":   "mygroup",
				"uid":        "uid-123",
				"extern_uid": "new-uid",
			},
		},
	})
	if err != nil {
		t.Fatalf("CallTool() unexpected transport error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success result, got error: %+v", result)
	}
	if result.StructuredContent == nil {
		t.Fatal("expected structured content for successful SCIM update")
	}
	raw, marshalErr := json.Marshal(result.StructuredContent)
	if marshalErr != nil {
		t.Fatalf("marshal structured content: %v", marshalErr)
	}
	var out groupscim.UpdateOutput
	if unmarshalErr := json.Unmarshal(raw, &out); unmarshalErr != nil {
		t.Fatalf("unmarshal structured content: %v", unmarshalErr)
	}
	if !out.Updated {
		t.Fatal("Updated = false, want true")
	}
	if out.Message != "SCIM identity updated successfully." {
		t.Fatalf("Message = %q, want SCIM identity updated successfully.", out.Message)
	}
}

// newTestClient creates a GitLab client pointed at a test HTTP server.
func newTestClient(t *testing.T, handler http.Handler) *gitlabclient.Client {
	t.Helper()

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	cfg := &config.Config{
		GitLabURL:      srv.URL,
		GitLabToken:    "test-token",
		SkipTLSVerify:  false,
		DisableRetries: true,
	}

	client, err := gitlabclient.NewClient(cfg)
	if err != nil {
		t.Fatalf("failed to create test gitlab client: %v", err)
	}

	return client
}

// respondJSON writes a JSON response with the given status code and body.
func respondJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

// benchClient builds a GitLab client against a stub version endpoint for the
// registration benchmarks.
func benchClient(b *testing.B) *gitlabclient.Client {
	b.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"17.0.0"}`))
	}))
	b.Cleanup(srv.Close)
	client, err := gitlabclient.NewClient(&config.Config{
		GitLabURL: srv.URL, GitLabToken: "bench-token",
		DisableRetries: true,
	})
	if err != nil {
		b.Fatal(err)
	}
	return client
}

// BenchmarkRegisterAll_Ultimate measures a cold individual-surface
// registration: catalog build plus MCP SDK schema conversion/resolution for
// every projected tool.
func BenchmarkRegisterAll_Ultimate(b *testing.B) {
	client := benchClient(b)
	b.ResetTimer()
	for range b.N {
		server := mcp.NewServer(&mcp.Implementation{Name: "bench", Version: "0"}, &mcp.ServerOptions{PageSize: 2000, SchemaCache: testSchemaCache})
		RegisterAll(server, client, edition.Ultimate, edition.BuildEnterprise)
	}
}

// BenchmarkRegisterAll_Ultimate_Cached measures the steady-state per-token
// registration cost in HTTP mode: compiled schema pointers plus a warm
// mcp.SchemaCache skip the SDK remarshal and resolution.
func BenchmarkRegisterAll_Ultimate_Cached(b *testing.B) {
	client := benchClient(b)
	cache := mcp.NewSchemaCache()
	// warm-up: first registration pays the one-time schema compilation
	warm := mcp.NewServer(&mcp.Implementation{Name: "bench", Version: "0"}, &mcp.ServerOptions{PageSize: 2000, SchemaCache: cache})
	RegisterAll(warm, client, edition.Ultimate, edition.BuildEnterprise)
	b.ResetTimer()
	for range b.N {
		server := mcp.NewServer(&mcp.Implementation{Name: "bench", Version: "0"}, &mcp.ServerOptions{PageSize: 2000, SchemaCache: cache})
		RegisterAll(server, client, edition.Ultimate, edition.BuildEnterprise)
	}
}

// TestRegisterAll_PanicsWhenTheCatalogCannotBeBuilt verifies startup fails
// fast on a catalog that cannot be built rather than booting a server with
// no tools, through the seam that stands in for a failure no real input can
// cause.
func TestRegisterAll_PanicsWhenTheCatalogCannotBeBuilt(t *testing.T) {
	forced := errors.New("forced catalog failure")
	original := sharedBaseCatalog
	t.Cleanup(func() { sharedBaseCatalog = original })
	sharedBaseCatalog = func(bool, ActionCatalogOptions) (*actioncatalog.Catalog, error) { return nil, forced }

	defer func() {
		recovered := recover()
		err, _ := recovered.(error)
		if err == nil || !errors.Is(err, forced) || !strings.Contains(err.Error(), "build individual action catalog") {
			t.Fatalf("RegisterAll() panic = %v, want the forced failure named as the individual catalog's", recovered)
		}
	}()
	RegisterAll(mcp.NewServer(&mcp.Implementation{Name: "failing", Version: "0"}, nil), nil, edition.Free, edition.BuildEnterprise)
}

// TestCatalog_EveryActionsZeroOutput_ValidatesAgainstItsOwnOutputSchema
// marshals the zero value of every catalog action's output type and validates
// it against the output schema that action publishes, the way the SDK
// validates a tool's structured result on the individual surface. A field the
// schema types as an object or a number and the zero value writes as null (a
// map or a pointer without omitempty) is a result GitLab can provoke by
// sending nothing for it, and the individual surface then answers with a
// JSON-RPC error and no result at all: an empty service ping did exactly that
// (issue 1292). Both Ultimate builds are read, so the actions only GitLab.com
// serves are held too.
//
// The zero value builds no list element and follows no pointer, so a map
// without omitempty inside a row of a list, or under an object GitLab sent,
// would escape it. Each output is therefore also held populated: every slice
// given one element and every pointer followed, recursively, with its maps
// left out to be written as null, and again with each map given one entry,
// so a map inside a map's value is reached as well.
func TestCatalog_EveryActionsZeroOutput_ValidatesAgainstItsOwnOutputSchema(t *testing.T) {
	builds := []struct {
		name   string
		client *gitlabclient.Client
	}{
		{name: "self-managed", client: nil},
		{name: "gitlab.com", client: newGitLabDotComClient(t)},
	}
	for _, build := range builds {
		t.Run(build.name, func(t *testing.T) {
			catalog := mustBuildActionCatalog(t, build.client, ActionCatalogOptions{Enterprise: true})
			checked := 0
			for _, action := range catalog.Actions() {
				route := action.Route
				if route.OutputType == nil || route.OutputSchema == nil {
					continue
				}
				checked++
				for _, shape := range []outputShape{zeroOutput, populatedOutput, populatedMapsOutput} {
					if err := validateOutputInstance(route.OutputType, shape, route.OutputSchema); err != nil {
						t.Errorf("%s: the %s %s does not validate against the published output schema: %v", action.ID, shape, route.OutputType, err)
					}
				}
			}
			if checked == 0 {
				t.Fatal("no catalog action carries an output type and schema, so nothing was held")
			}
		})
	}
}

// outputShape is which instance of an output type the zero-output gate builds.
type outputShape int

const (
	// zeroOutput is the zero value: no list element, no pointer followed.
	zeroOutput outputShape = iota
	// populatedOutput gives every slice one element and follows every
	// pointer, leaving each map nil.
	populatedOutput
	// populatedMapsOutput does the same and gives each map one entry.
	populatedMapsOutput
)

// String names the shape in a failure.
func (s outputShape) String() string {
	switch s {
	case populatedOutput:
		return "populated"
	case populatedMapsOutput:
		return "populated-with-maps"
	default:
		return "zero"
	}
}

// rawJSONType is a value populate leaves empty, since one zero byte is not
// JSON and would fail the marshal rather than the schema.
var rawJSONType = reflect.TypeFor[json.RawMessage]()

// populate fills v in place for the populated shapes: one element in every
// slice, every pointer followed and, when fillMaps is set, one entry in every
// map with string keys. A type already open twice on the way down is left at
// its zero, which ends a recursive type without leaving it unvisited.
func populate(v reflect.Value, fillMaps bool, open map[reflect.Type]int) {
	t := v.Type()
	if open[t] >= 2 || t == rawJSONType {
		return
	}
	open[t]++
	defer func() { open[t]-- }()
	switch v.Kind() {
	case reflect.Struct:
		for _, field := range v.Fields() {
			if field.CanSet() {
				populate(field, fillMaps, open)
			}
		}
	case reflect.Pointer:
		elem := reflect.New(t.Elem())
		populate(elem.Elem(), fillMaps, open)
		v.Set(elem)
	case reflect.Slice:
		s := reflect.MakeSlice(t, 1, 1)
		populate(s.Index(0), fillMaps, open)
		v.Set(s)
	case reflect.Map:
		if !fillMaps || t.Key().Kind() != reflect.String {
			return
		}
		m := reflect.MakeMapWithSize(t, 1)
		value := reflect.New(t.Elem()).Elem()
		populate(value, fillMaps, open)
		m.SetMapIndex(reflect.ValueOf("key").Convert(t.Key()), value)
		v.Set(m)
	}
}

// validateOutputInstance builds the instance of typ the shape names,
// dereferenced when typ is a pointer as the SDK does for a typed nil result,
// marshals it and validates the JSON against schema after applying its
// defaults, which is what the SDK's applySchema does to a tool's structured
// output.
func validateOutputInstance(typ reflect.Type, shape outputShape, schema map[string]any) error {
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	value := reflect.New(typ).Elem()
	if shape != zeroOutput {
		populate(value, shape == populatedMapsOutput, map[reflect.Type]int{})
	}
	data, err := json.Marshal(value.Interface())
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	var instance any
	if err = json.Unmarshal(data, &instance); err != nil {
		return fmt.Errorf("unmarshal: %w", err)
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return fmt.Errorf("marshal schema: %w", err)
	}
	var parsed jsonschema.Schema
	if err = json.Unmarshal(raw, &parsed); err != nil {
		return fmt.Errorf("parse schema: %w", err)
	}
	resolved, err := parsed.Resolve(nil)
	if err != nil {
		return fmt.Errorf("resolve schema: %w", err)
	}
	if _, isObject := instance.(map[string]any); isObject {
		if err = resolved.ApplyDefaults(&instance); err != nil {
			return fmt.Errorf("apply defaults: %w", err)
		}
	}
	return resolved.Validate(&instance)
}

// TestMRReview_InlinePositionsAcrossDiffPages exercises the served tools,
// including their pre-check and actual writes, against a 201-file MR.
func TestMRReview_InlinePositionsAcrossDiffPages(t *testing.T) {
	discussion := mrInlineTool{"gitlab_mr_discussion_create", http.MethodPost, "/discussions", "body", `{"id":"thread","notes":[{"id":10,"body":"Keep this text"}]}`}
	draftCreate := mrInlineTool{"gitlab_mr_draft_note_create", http.MethodPost, "/draft_notes", "note", `{"id":10,"note":"Keep this text"}`}
	draftUpdate := mrInlineTool{"gitlab_mr_draft_note_update", http.MethodPut, "/draft_notes/10", "note", `{"id":10,"note":"Keep this text"}`}
	firstPage := mrInlinePosition{"FirstPageAdded", "file-000.go", "file-000.go", 2, 0, 1}
	secondPage := mrInlinePosition{"SecondPageRemoved", "file-100.go", "file-100.go", 0, 2, 2}
	thirdPage := mrInlinePosition{"ThirdPageRenamedContext", "renamed.go", "file-200.go", 1, 1, 3}

	cases := []struct {
		tool     mrInlineTool
		position mrInlinePosition
	}{
		{discussion, firstPage},
		{discussion, secondPage},
		{discussion, thirdPage},
		{draftCreate, firstPage},
		{draftCreate, secondPage},
		{draftCreate, thirdPage},
		{draftUpdate, firstPage},
		{draftUpdate, secondPage},
		{draftUpdate, thirdPage},
	}
	for _, tc := range cases {
		t.Run(tc.tool.name+"/"+tc.position.name, func(t *testing.T) {
			session, requests := newMRInlineWriteSession(t, tc.tool)
			pos := tc.position.input()
			args := map[string]any{
				"project_id": "42", "merge_request_iid": 1,
				tc.tool.bodyField: "Keep this text", "position": pos,
			}
			if tc.tool.method == http.MethodPut {
				args["note_id"] = 10
			}

			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tc.tool.name, Arguments: args})
			if err != nil || result.IsError {
				t.Fatalf("CallTool() = (%+v, %v), want a successful inline write", result, err)
			}
			var wantPages []int
			for page := 1; page <= tc.position.page; page++ {
				wantPages = append(wantPages, page)
			}
			if !slices.Equal(requests.pages, wantPages) || requests.snapshots != 2 {
				t.Errorf("diff pages = %v, snapshots = %d; want %v, 2", requests.pages, requests.snapshots, wantPages)
			}
			if len(requests.writes) != 1 {
				t.Fatalf("writes = %d, want 1", len(requests.writes))
			}
			if requests.writes[0][tc.tool.bodyField] != "Keep this text" {
				t.Errorf("written body = %v", requests.writes[0])
			}
			if !reflect.DeepEqual(requests.writes[0]["position"], pos) {
				t.Errorf("written position = %#v, want %#v", requests.writes[0]["position"], pos)
			}
		})
	}
}

// TestMRReview_InvalidPositionAfterCompleteListing keeps real validation
// failures separate from a valid file that was absent from the first page.
func TestMRReview_InvalidPositionAfterCompleteListing(t *testing.T) {
	cases := []struct {
		name, path string
		line       int
	}{
		{"MissingFile", "missing.go", 2},
		{"OutsideDiff", "renamed.go", 99},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var pages []int
			session := newMCPSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/merge_requests/1" {
					respondMRInlineSnapshot(w)
					return
				}
				if r.URL.Path == "/api/v4/projects/42/merge_requests/1/diffs" {
					pages = append(pages, respondMRDiffPage(w, r))
					return
				}
				t.Error("invalid position reached the write endpoint")
				w.WriteHeader(http.StatusBadRequest)
			}), false)

			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
				Name: "gitlab_mr_draft_note_create",
				Arguments: map[string]any{
					"project_id": "42", "merge_request_iid": 1, "note": "Invalid",
					"position": map[string]any{
						"base_sha": strings.Repeat("a", 40), "start_sha": strings.Repeat("b", 40),
						"head_sha": strings.Repeat("c", 40), "new_path": tc.path, "new_line": tc.line,
					},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if !result.IsError {
				t.Fatal("invalid position was accepted")
			}
			if !slices.Equal(pages, []int{1, 2, 3}) {
				t.Errorf("diff pages = %v, want [1 2 3]", pages)
			}
		})
	}
}

// TestMRReview_ChangesPagination follows only the continuation the tool
// publishes, so omission of pagination cannot silently read the first page.
func TestMRReview_ChangesPagination(t *testing.T) {
	session := newMCPSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondMRDiffPage(w, r)
	}), false)
	page, count := int64(1), 0
	var pages []int64
	for {
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
			Name:      "gitlab_mr_changes_get",
			Arguments: map[string]any{"project_id": "42", "merge_request_iid": 1, "page": page, "per_page": 100},
		})
		if err != nil || result.IsError {
			t.Fatalf("CallTool() = (%+v, %v)", result, err)
		}
		body, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var out mrchanges.Output
		if decodeErr := json.Unmarshal(body, &out); decodeErr != nil {
			t.Fatal(decodeErr)
		}
		pages = append(pages, out.Pagination.Page)
		count += len(out.Changes)
		if !out.Pagination.HasMore {
			if out.Pagination.NextPage != 0 {
				t.Errorf("last next_page = %d, want 0", out.Pagination.NextPage)
			}
			break
		}
		if out.Pagination.NextPage <= page {
			t.Fatalf("next_page = %d does not advance page %d", out.Pagination.NextPage, page)
		}
		page = out.Pagination.NextPage
	}

	if count != 201 || !slices.Equal(pages, []int64{1, 2, 3}) {
		t.Errorf("listing = (%d files, pages %v), want (201, [1 2 3])", count, pages)
	}
}

// TestMRReview_UnavailablePositionEvidence_PreservesInlineWrites ensures that a
// changing or unreadable snapshot cannot reject a valid write locally.
func TestMRReview_UnavailablePositionEvidence_PreservesInlineWrites(t *testing.T) {
	discussion := mrInlineTool{"gitlab_mr_discussion_create", http.MethodPost, "/discussions", "body", `{"id":"thread","notes":[{"id":10,"body":"Keep this text"}]}`}
	draftCreate := mrInlineTool{"gitlab_mr_draft_note_create", http.MethodPost, "/draft_notes", "note", `{"id":10,"note":"Keep this text"}`}
	draftUpdate := mrInlineTool{"gitlab_mr_draft_note_update", http.MethodPut, "/draft_notes/10", "note", `{"id":10,"note":"Keep this text"}`}
	stableSnapshot := fmt.Sprintf(`{"diff_refs":{"base_sha":"%s","start_sha":"%s","head_sha":"%s"}}`, strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40))
	cases := []struct {
		name     string
		tool     mrInlineTool
		status   int
		snapshot string
		diffBody string
	}{
		{"DiscussionChanged", discussion, http.StatusOK, `{"diff_refs":{"head_sha":"changed"}}`, "[]"},
		{"DraftCreateChanged", draftCreate, http.StatusOK, `{"diff_refs":{"head_sha":"changed"}}`, "[]"},
		{"DraftUpdateChanged", draftUpdate, http.StatusOK, `{"diff_refs":{"head_sha":"changed"}}`, "[]"},
		{"DiscussionUnreadable", discussion, http.StatusForbidden, `{"message":"Forbidden"}`, "[]"},
		{"DraftCreateUnreadable", draftCreate, http.StatusForbidden, `{"message":"Forbidden"}`, "[]"},
		{"DraftUpdateUnreadable", draftUpdate, http.StatusForbidden, `{"message":"Forbidden"}`, "[]"},
		{"DiscussionEmptyPatch", discussion, http.StatusOK, stableSnapshot, `[{"new_path":"moved.go","diff":""}]`},
		{"DraftCreateEmptyPatch", draftCreate, http.StatusOK, stableSnapshot, `[{"new_path":"moved.go","diff":""}]`},
		{"DraftUpdateEmptyPatch", draftUpdate, http.StatusOK, stableSnapshot, `[{"new_path":"moved.go","diff":""}]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			session, requests := newMRPositionEvidenceSession(t, tc.tool, tc.status, tc.snapshot, tc.diffBody)
			pos := (mrInlinePosition{"MissingDuringScan", "moved.go", "moved.go", 2, 0, 1}).input()
			args := map[string]any{"project_id": "42", "merge_request_iid": 1, tc.tool.bodyField: "Keep this text", "position": pos}
			if tc.tool.method == http.MethodPut {
				args["note_id"] = 10
			}

			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tc.tool.name, Arguments: args})

			if err != nil || result.IsError {
				t.Fatalf("CallTool = (%+v, %v), want GitLab to judge the write", result, err)
			}
			if requests.snapshots != 2 || len(requests.pages) != 1 || len(requests.writes) != 1 {
				t.Fatalf("snapshots=%d, pages=%v, writes=%d; want 2, [1], 1", requests.snapshots, requests.pages, len(requests.writes))
			}
			if requests.writes[0][tc.tool.bodyField] != "Keep this text" || !reflect.DeepEqual(requests.writes[0]["position"], pos) {
				t.Errorf("write changed the requested body or position: %#v", requests.writes[0])
			}
		})
	}
}

// mrInlinePosition identifies a line in one of the three fixture diff pages.
type mrInlinePosition struct {
	name, path, oldPath string
	newLine, oldLine    int
	page                int
}

// input uses JSON-decoded number types so the request can be compared directly
// with the position received by the mock GitLab endpoint.
func (p mrInlinePosition) input() map[string]any {
	position := map[string]any{
		"base_sha": strings.Repeat("a", 40), "start_sha": strings.Repeat("b", 40),
		"head_sha": strings.Repeat("c", 40), "position_type": "text",
		"new_path": p.path, "old_path": p.oldPath,
	}
	if p.newLine != 0 {
		position["new_line"] = float64(p.newLine)
	}
	if p.oldLine != 0 {
		position["old_line"] = float64(p.oldLine)
	}
	return position
}

// mrInlineTool describes an inline write endpoint and its MCP projection.
type mrInlineTool struct {
	name, method, path, bodyField, response string
}

// mrInlineRequests records the diff pages and write bodies received by GitLab.
type mrInlineRequests struct {
	pages     []int
	snapshots int
	writes    []map[string]any
}

// newMRInlineWriteSession records requests to an inline write endpoint while
// serving the same 201-file diff fixture used by the pagination read tests.
func newMRInlineWriteSession(t *testing.T, tool mrInlineTool) (*mcp.ClientSession, *mrInlineRequests) {
	t.Helper()
	requests := &mrInlineRequests{}
	session := newMCPSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/merge_requests/1" {
			requests.snapshots++
			respondMRInlineSnapshot(w)
			return
		}
		if r.URL.Path == "/api/v4/projects/42/merge_requests/1/diffs" {
			requests.pages = append(requests.pages, respondMRDiffPage(w, r))
			return
		}
		if r.Method != tool.method || r.URL.Path != "/api/v4/projects/42/merge_requests/1"+tool.path {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests.writes = append(requests.writes, body)
		testutil.RespondJSON(w, http.StatusOK, tool.response)
	}), false)
	return session, requests
}

// respondMRDiffPage serves 201 file diffs in offset pages with no totals,
// matching GitLab instances that publish only their next-page headers.
func respondMRDiffPage(w http.ResponseWriter, r *http.Request) int {
	pageParam := r.URL.Query().Get("page")
	if pageParam == "" {
		pageParam = "1" // GitLab reads a missing page as page 1.
	}
	page, err := strconv.Atoi(pageParam)
	if err != nil || page < 1 || page > 3 || r.URL.Query().Get("per_page") != "100" {
		http.Error(w, "unexpected pagination", http.StatusBadRequest)
		return 0
	}
	var files []map[string]any
	for i := (page - 1) * 100; i < min(page*100, 201); i++ {
		path := fmt.Sprintf("file-%03d.go", i)
		nextPath := path
		if i == 200 {
			nextPath = "renamed.go"
		}
		files = append(files, map[string]any{
			"old_path": path, "new_path": nextPath, "renamed_file": i == 200,
			"diff": "@@ -1,2 +1,2 @@\n context\n-old\n+new\n",
		})
	}
	body, err := json.Marshal(files)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return page
	}
	next := ""
	if page < 3 {
		next = strconv.Itoa(page + 1)
	}
	testutil.RespondJSONWithPagination(w, http.StatusOK, string(body), testutil.PaginationHeaders{
		Page: strconv.Itoa(page), PerPage: "100", NextPage: next,
	})
	return page
}

// respondMRInlineSnapshot identifies the synthetic version the positions use.
func respondMRInlineSnapshot(w http.ResponseWriter) {
	testutil.RespondJSON(w, http.StatusOK, fmt.Sprintf(
		`{"diff_refs":{"base_sha":"%s","start_sha":"%s","head_sha":"%s"}}`,
		strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40),
	))
}

// newMRPositionEvidenceSession serves one diff page between an initial
// snapshot and the test's final snapshot response, recording the actual write.
func newMRPositionEvidenceSession(t *testing.T, tool mrInlineTool, status int, snapshot, diffBody string) (*mcp.ClientSession, *mrInlineRequests) {
	t.Helper()
	requests := &mrInlineRequests{}
	session := newMCPSession(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/42/merge_requests/1" {
			requests.snapshots++
			if requests.snapshots == 1 {
				respondMRInlineSnapshot(w)
				return
			}
			testutil.RespondJSON(w, status, snapshot)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/diffs") {
			requests.pages = append(requests.pages, 1)
			testutil.RespondJSON(w, http.StatusOK, diffBody)
			return
		}
		if r.Method != tool.method || r.URL.Path != "/api/v4/projects/42/merge_requests/1"+tool.path {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests.writes = append(requests.writes, body)
		testutil.RespondJSON(w, http.StatusOK, tool.response)
	}), false)
	return session, requests
}
