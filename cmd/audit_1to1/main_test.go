// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/enums"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/grants"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/params"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/paths"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/required"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/routes"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/structs"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apidocs"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cmdutil"
	_ "github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/serialtypecheck" // serial type-checking under -race, golang/go#81122
)

// runScope runs one scope the way the command runs it with -gaps-only and no
// documentation comparison, which is what every case below asks for.
func runScope(scope, outputPath string) error {
	return run(options{scope: scope, gapsOnly: true, outputPath: outputPath})
}

// captureFatal replaces fatalf with a recorder and returns the messages it
// received, so a fatal path can be asserted on instead of exiting the test
// binary.
func captureFatal(t *testing.T) *[]string {
	t.Helper()
	original := fatalf
	t.Cleanup(func() { fatalf = original })
	var messages []string
	fatalf = func(message string, args ...any) {
		messages = append(messages, strings.TrimSpace(fmt.Sprintf(message, args...)))
	}
	return &messages
}

// resetFlags gives main a fresh flag set and the given arguments, restoring
// both afterwards, so main can be called more than once in one process.
func resetFlags(t *testing.T, args ...string) {
	t.Helper()
	originalArgs, originalFlags := os.Args, flag.CommandLine
	t.Cleanup(func() {
		os.Args, flag.CommandLine = originalArgs, originalFlags
	})
	os.Args = append([]string{"audit_1to1"}, args...)
	flag.CommandLine = flag.NewFlagSet("audit_1to1", flag.ContinueOnError)
}

// TestMain_Arguments_DispatchToTheModeAndReportFatalErrors runs main itself:
// a single-scope audit writes its report and exits normally, an invalid scope
// and the retired metadata scope reach the fatal path with the parse error,
// and -validate-docs in offline mode with nothing cached reaches the fatal
// path with the stale citations.
func TestMain_Arguments_DispatchToTheModeAndReportFatalErrors(t *testing.T) {
	cases := []struct {
		name string
		// args returns what main is given and the file it was told to write,
		// so the case that claims a report can read the report back. Naming
		// the path in the argument list alone left "writes its report"
		// asserted by nothing but the absence of a fatal message.
		args      func(t *testing.T) (args []string, output string)
		wantFatal string
	}{
		{
			name: "actions_scope_writes_its_report",
			args: func(t *testing.T) ([]string, string) {
				t.Helper()
				output := filepath.Join(t.TempDir(), "actions.json")
				return []string{"-scope=actions", "-gaps-only", "-output", output}, output
			},
		},
		{
			name:      "invalid_scope_is_fatal",
			args:      func(*testing.T) ([]string, string) { return []string{"-scope=bogus"}, "" },
			wantFatal: `invalid scope "bogus"`,
		},
		{
			name:      "retired_metadata_scope_is_fatal",
			args:      func(*testing.T) ([]string, string) { return []string{"-scope=metadata"}, "" },
			wantFatal: `scope "metadata" (R-META) is retired`,
		},
		{
			name: "validate_docs_offline_without_a_cache_is_fatal",
			args: func(t *testing.T) ([]string, string) {
				t.Helper()
				output := filepath.Join(t.TempDir(), "docs.json")
				return []string{"-validate-docs", "-offline", "-output", output}, output
			},
			wantFatal: "stale doc/api citations found",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			messages := captureFatal(t)
			args, output := tc.args(t)
			resetFlags(t, args...)
			main()
			switch {
			case tc.wantFatal == "" && len(*messages) != 0:
				t.Errorf("main reported %v, want a clean exit", *messages)
			case tc.wantFatal != "" && (len(*messages) != 1 || !strings.Contains((*messages)[0], tc.wantFatal)):
				t.Errorf("main reported %v, want one fatal message containing %q", *messages, tc.wantFatal)
			}
			if output == "" {
				return
			}
			if doc := readJSONFile(t, output); doc["schema_version"] == nil {
				t.Errorf("report at %s carries no schema_version (keys %v)", output, keysOf(doc))
			}
		})
	}
}

// TestRunValidateDocsMode_MissingRoot_IsFatal verifies the mode stops at a
// repository root it cannot find, before building a fetcher against it.
func TestRunValidateDocsMode_MissingRoot_IsFatal(t *testing.T) {
	messages := captureFatal(t)
	original := repositoryRoot
	t.Cleanup(func() { repositoryRoot = original })
	repositoryRoot = func(string) (string, error) { return "", errors.New("no go.mod above here") }

	runValidateDocsMode(filepath.Join(t.TempDir(), "docs.json"), "", false, true, 0)
	if len(*messages) != 1 || !strings.Contains((*messages)[0], "find repository root: no go.mod above here") {
		t.Errorf("fatal messages = %v, want the root error", *messages)
	}
}

// TestRunValidateDocsMode_EveryCitationCached_ExitsWithoutAFatal verifies the
// mode's other ending: a validation that finds nothing stale writes its report
// and returns, rather than reaching the fatal path.
//
// Until now only the failing ending was driven, so the branch that decides
// between them was evaluated one way in every run and a mode that always
// exited fatally would have passed. The tree is planted, because the
// repository's own citations are hundreds of pages nothing local can answer
// for; the cache is the one the fetcher reads for that root at master, so the
// mode builds its own fetcher exactly as it does in production.
func TestRunValidateDocsMode_EveryCitationCached_ExitsWithoutAFatal(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cmd/audit_1to1/main.go":                     "package main // see doc/api/alpha.md",
		".cache/gitlab-api-docs@master/alpha.md":     "# alpha",
		".cache/gitlab-api-docs@master/unrelated.md": "# not cited by the planted source",
	})

	original := repositoryRoot
	t.Cleanup(func() { repositoryRoot = original })
	repositoryRoot = func(string) (string, error) { return root, nil }
	messages := captureFatal(t)

	output := filepath.Join(t.TempDir(), "docs.json")
	runValidateDocsMode(output, "", false, true, 0)

	if len(*messages) != 0 {
		t.Fatalf("runValidateDocsMode reported %v, want a clean exit", *messages)
	}
	doc := readJSONFile(t, output)
	if checked, _ := doc["checked"].(float64); checked != 1 {
		t.Errorf("report checked = %v, want the one cited area", doc["checked"])
	}
	if okCount, _ := doc["ok"].(float64); okCount != 1 {
		t.Errorf("report ok = %v, want the one cited area validated", doc["ok"])
	}
}

// TestMain_PathsScope_CarriesEachFlagToTheFieldItNames verifies the two flags
// the paths scope reads land in their own field of [paths.Options], driven
// through main so the flag set itself is what fills them.
//
// -gaps-only and -check-endpoints are both booleans and were only ever passed
// together with the same value, so the options literal could have crossed them
// and every assertion would have held. Each case therefore sets one and leaves
// the other, and the shard directory beside them is a third value no other
// field could be holding.
func TestMain_PathsScope_CarriesEachFlagToTheFieldItNames(t *testing.T) {
	original := pathsRun
	t.Cleanup(func() { pathsRun = original })
	var got paths.Options
	pathsRun = func(_ string, opts paths.Options) ([]byte, bool, error) {
		got = opts
		return []byte("{}\n"), true, nil
	}

	cases := []struct {
		name          string
		args          []string
		wantGaps      bool
		wantEndpoints bool
		wantDir       string
	}{
		{name: "endpoints_without_gaps_only", args: []string{"-check-endpoints"}, wantEndpoints: true},
		{name: "gaps_only_without_endpoints", args: []string{"-gaps-only"}, wantGaps: true},
		{name: "the_shard_directory", args: []string{"-e2e-calls", "/tmp/e2e-calls-fixture"}, wantDir: "/tmp/e2e-calls-fixture"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got = paths.Options{}
			messages := captureFatal(t)
			args := append([]string{"-scope=paths", "-output", filepath.Join(t.TempDir(), "paths.json")}, testCase.args...)
			resetFlags(t, args...)

			main()

			if len(*messages) != 0 {
				t.Fatalf("main reported %v, want a clean run", *messages)
			}
			if got.GapsOnly != testCase.wantGaps {
				t.Errorf("GapsOnly = %v, want %v", got.GapsOnly, testCase.wantGaps)
			}
			if got.CheckEndpoints != testCase.wantEndpoints {
				t.Errorf("CheckEndpoints = %v, want %v", got.CheckEndpoints, testCase.wantEndpoints)
			}
			if got.E2ECallsDir != testCase.wantDir {
				t.Errorf("E2ECallsDir = %q, want %q", got.E2ECallsDir, testCase.wantDir)
			}
		})
	}
}

// TestMain_GrantsScope_CarriesItsFlagsToTheFieldsTheyName runs main with
// -scope=grants and holds each flag to the field it sets, the other left at
// its zero value, for the reason the paths case above gives: two fields and
// two flags are two chances to cross them.
func TestMain_GrantsScope_CarriesItsFlagsToTheFieldsTheyName(t *testing.T) {
	original := grantsRun
	t.Cleanup(func() { grantsRun = original })
	var got grants.Options
	grantsRun = func(_ string, opts grants.Options) ([]byte, bool, error) {
		got = opts
		return []byte("{}\n"), true, nil
	}
	cases := []struct {
		name     string
		args     []string
		wantGaps bool
		wantDir  string
	}{
		{name: "gaps_only", args: []string{"-gaps-only"}, wantGaps: true},
		{name: "the_shard_directory", args: []string{"-e2e-calls", "/tmp/e2e-calls-fixture"}, wantDir: "/tmp/e2e-calls-fixture"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got = grants.Options{}
			messages := captureFatal(t)
			resetFlags(t, append([]string{"-scope=grants", "-output", filepath.Join(t.TempDir(), "grants.json")}, testCase.args...)...)

			main()

			if len(*messages) != 0 {
				t.Fatalf("main reported %v, want a clean run", *messages)
			}
			if got.GapsOnly != testCase.wantGaps || got.E2ECallsDir != testCase.wantDir {
				t.Errorf("Options = %+v, want GapsOnly %t and E2ECallsDir %q", got, testCase.wantGaps, testCase.wantDir)
			}
		})
	}
}

// TestMain_RequiredScope_CarriesGapsOnly runs main with -scope=required and
// holds -gaps-only to the one option it sets, both ways, so a run that drops
// the flag and one that sets it regardless are told apart.
func TestMain_RequiredScope_CarriesGapsOnly(t *testing.T) {
	original := requiredRun
	t.Cleanup(func() { requiredRun = original })
	var got required.Options
	requiredRun = func(_ string, opts required.Options) ([]byte, bool, error) {
		got = opts
		return []byte("{}\n"), true, nil
	}
	for name, testCase := range map[string]struct {
		args     []string
		wantGaps bool
	}{
		"gaps_only": {args: []string{"-gaps-only"}, wantGaps: true},
		"full":      {},
	} {
		t.Run(name, func(t *testing.T) {
			got = required.Options{GapsOnly: !testCase.wantGaps}
			messages := captureFatal(t)
			resetFlags(t, append([]string{"-scope=required", "-output", filepath.Join(t.TempDir(), "required.json")}, testCase.args...)...)

			main()

			if len(*messages) != 0 {
				t.Fatalf("main reported %v, want a clean run", *messages)
			}
			if got.GapsOnly != testCase.wantGaps {
				t.Errorf("Options.GapsOnly = %t, want %t", got.GapsOnly, testCase.wantGaps)
			}
		})
	}
}

// TestMain_ParamsScope_CarriesGapsOnly runs main with -scope=params and
// holds -gaps-only to the one option it sets, both ways.
func TestMain_ParamsScope_CarriesGapsOnly(t *testing.T) {
	original := paramsRun
	t.Cleanup(func() { paramsRun = original })
	var got params.Options
	paramsRun = func(_ string, opts params.Options) ([]byte, bool, error) {
		got = opts
		return []byte("{}\n"), true, nil
	}
	for name, testCase := range map[string]struct {
		args     []string
		wantGaps bool
	}{
		"gaps_only": {args: []string{"-gaps-only"}, wantGaps: true},
		"full":      {},
	} {
		t.Run(name, func(t *testing.T) {
			got = params.Options{GapsOnly: !testCase.wantGaps}
			messages := captureFatal(t)
			resetFlags(t, append([]string{"-scope=params", "-output", filepath.Join(t.TempDir(), "params.json")}, testCase.args...)...)

			main()

			if len(*messages) != 0 {
				t.Fatalf("main reported %v, want a clean run", *messages)
			}
			if got.GapsOnly != testCase.wantGaps {
				t.Errorf("Options.GapsOnly = %t, want %t", got.GapsOnly, testCase.wantGaps)
			}
		})
	}
}

// TestMain_RoutesScope_CarriesGapsOnly runs main with -scope=routes and
// holds -gaps-only to the one option it sets, both ways.
func TestMain_RoutesScope_CarriesGapsOnly(t *testing.T) {
	original := routesRun
	t.Cleanup(func() { routesRun = original })
	var got routes.Options
	routesRun = func(_ string, opts routes.Options) ([]byte, bool, error) {
		got = opts
		return []byte("{}\n"), true, nil
	}
	for name, testCase := range map[string]struct {
		args     []string
		wantGaps bool
	}{
		"gaps_only": {args: []string{"-gaps-only"}, wantGaps: true},
		"full":      {},
	} {
		t.Run(name, func(t *testing.T) {
			got = routes.Options{GapsOnly: !testCase.wantGaps}
			messages := captureFatal(t)
			resetFlags(t, append([]string{"-scope=routes", "-output", filepath.Join(t.TempDir(), "routes.json")}, testCase.args...)...)

			main()

			if len(*messages) != 0 {
				t.Fatalf("main reported %v, want a clean run", *messages)
			}
			if got.GapsOnly != testCase.wantGaps {
				t.Errorf("Options.GapsOnly = %t, want %t", got.GapsOnly, testCase.wantGaps)
			}
		})
	}
}

// TestRun_AnalyzerFailures_AreNamedByStream verifies each seam-reachable
// failure of the merged run and the single-scope run surfaces with the name
// of the stream that failed, and that a gate reporting findings fails the run
// after the report was written.
func TestRun_AnalyzerFailures_AreNamedByStream(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name    string
		scope   string
		arrange func(t *testing.T)
		wantErr string
		// wantReport is set for the two gates, which write their report before
		// refusing so a reader of the failure holds the same artifact a passing
		// run would have produced. The analyzer failures above them produce no
		// report at all, having failed before there was one to write.
		wantReport bool
	}{
		{
			name: "merged_root_missing", scope: "all",
			arrange: func(t *testing.T) {
				t.Helper()
				original := repositoryRoot
				t.Cleanup(func() { repositoryRoot = original })
				repositoryRoot = func(string) (string, error) { return "", boom }
			},
			wantErr: "find repository root: boom",
		},
		{
			name: "single_root_missing", scope: "structs",
			arrange: func(t *testing.T) {
				t.Helper()
				original := repositoryRoot
				t.Cleanup(func() { repositoryRoot = original })
				repositoryRoot = func(string) (string, error) { return "", boom }
			},
			wantErr: "find repository root: boom",
		},
		{
			name: "struct_stream_fails", scope: "all",
			arrange: func(t *testing.T) {
				t.Helper()
				original := structsRun
				t.Cleanup(func() { structsRun = original })
				structsRun = func(string, bool) ([]byte, error) { return nil, boom }
			},
			wantErr: "struct report: boom",
		},
		{
			name: "action_stream_fails", scope: "all",
			arrange: func(t *testing.T) {
				t.Helper()
				originalStructs, originalActions := structsRun, actionsRun
				t.Cleanup(func() { structsRun, actionsRun = originalStructs, originalActions })
				structsRun = func(string, bool) ([]byte, error) { return []byte(`{"packages":[]}`), nil }
				actionsRun = func(string, bool) ([]byte, error) { return nil, boom }
			},
			wantErr: "action report: boom",
		},
		{
			name: "enum_stream_fails", scope: "all",
			arrange: func(t *testing.T) {
				t.Helper()
				originalStructs, originalActions, originalEnums := structsRun, actionsRun, enumsRun
				t.Cleanup(func() { structsRun, actionsRun, enumsRun = originalStructs, originalActions, originalEnums })
				structsRun = func(string, bool) ([]byte, error) { return []byte(`{"packages":[]}`), nil }
				actionsRun = func(string, bool) ([]byte, error) { return []byte(`{"services":[]}`), nil }
				enumsRun = func(string, bool) ([]byte, bool, error) { return nil, false, boom }
			},
			wantErr: "enum report: boom",
		},
		{
			name: "sdk_gate_reports_findings", scope: "sdk",
			arrange: func(t *testing.T) {
				t.Helper()
				original := sdkRun
				t.Cleanup(func() { sdkRun = original })
				sdkRun = func(string, bool) ([]byte, bool, error) { return []byte("{}\n"), false, nil }
			},
			wantErr: "SDK parity findings", wantReport: true,
		},
		{
			name: "paths_gate_reports_findings", scope: scopePaths,
			arrange: func(t *testing.T) {
				t.Helper()
				original := pathsRun
				t.Cleanup(func() { pathsRun = original })
				pathsRun = func(string, paths.Options) ([]byte, bool, error) {
					return []byte("{}\n"), false, nil
				}
			},
			wantErr: "request-path findings", wantReport: true,
		},
		{
			name: "grants_gate_reports_findings", scope: scopeGrants,
			arrange: func(t *testing.T) {
				t.Helper()
				original := grantsRun
				t.Cleanup(func() { grantsRun = original })
				grantsRun = func(string, grants.Options) ([]byte, bool, error) { return []byte("{}\n"), false, nil }
			},
			wantErr: "fine-grained grant inconsistencies", wantReport: true,
		},
		{
			name: "grants_scope_fails", scope: scopeGrants,
			arrange: func(t *testing.T) {
				t.Helper()
				original := grantsRun
				t.Cleanup(func() { grantsRun = original })
				grantsRun = func(string, grants.Options) ([]byte, bool, error) { return nil, false, boom }
			},
			wantErr: "boom",
		},
		{
			name: "required_gate_reports_findings", scope: scopeRequired,
			arrange: func(t *testing.T) {
				t.Helper()
				original := requiredRun
				t.Cleanup(func() { requiredRun = original })
				requiredRun = func(string, required.Options) ([]byte, bool, error) { return []byte("{}\n"), false, nil }
			},
			wantErr: "requiredness disagreements", wantReport: true,
		},
		{
			name: "required_scope_fails", scope: scopeRequired,
			arrange: func(t *testing.T) {
				t.Helper()
				original := requiredRun
				t.Cleanup(func() { requiredRun = original })
				requiredRun = func(string, required.Options) ([]byte, bool, error) { return nil, false, boom }
			},
			wantErr: "boom",
		},
		{
			name: "params_gate_reports_unanswered_params_and_stale_declarations", scope: scopeParams,
			arrange: func(t *testing.T) {
				t.Helper()
				original := paramsRun
				t.Cleanup(func() { paramsRun = original })
				paramsRun = func(string, params.Options) ([]byte, bool, error) { return []byte("{}\n"), false, nil }
			},
			wantErr: "params of a reached route no recorded request carries, or of a route answered over GraphQL no input offers, " +
				"that no declaration answers, or declarations that answer nothing",
			wantReport: true,
		},
		{
			name: "params_scope_fails", scope: scopeParams,
			arrange: func(t *testing.T) {
				t.Helper()
				original := paramsRun
				t.Cleanup(func() { paramsRun = original })
				paramsRun = func(string, params.Options) ([]byte, bool, error) { return nil, false, boom }
			},
			wantErr: "boom",
		},
		{
			name: "routes_gate_reports_unanswered_routes_and_stale_declarations", scope: scopeRoutes,
			arrange: func(t *testing.T) {
				t.Helper()
				original := routesRun
				t.Cleanup(func() { routesRun = original })
				routesRun = func(string, routes.Options) ([]byte, bool, error) { return []byte("{}\n"), false, nil }
			},
			wantErr: "live routes nothing answers, or route declarations that no longer describe the tree", wantReport: true,
		},
		{
			name: "routes_scope_fails", scope: scopeRoutes,
			arrange: func(t *testing.T) {
				t.Helper()
				original := routesRun
				t.Cleanup(func() { routesRun = original })
				routesRun = func(string, routes.Options) ([]byte, bool, error) { return nil, false, boom }
			},
			wantErr: "boom",
		},
		{
			name: "enum_routes_gate_reports_differing_enums_open_inputs_and_stale_declarations", scope: scopeEnumRoutes,
			arrange: func(t *testing.T) {
				t.Helper()
				original := enumRoutesRun
				t.Cleanup(func() { enumRoutesRun = original })
				enumRoutesRun = func(string, enums.RouteOptions) ([]byte, bool, error) { return []byte("{}\n"), false, nil }
			},
			wantErr: "published enums whose values differ from their route's, closed inputs published with no enum, or enum declarations that answer nothing", wantReport: true,
		},
		{
			name: "enum_routes_scope_fails", scope: scopeEnumRoutes,
			arrange: func(t *testing.T) {
				t.Helper()
				original := enumRoutesRun
				t.Cleanup(func() { enumRoutesRun = original })
				enumRoutesRun = func(string, enums.RouteOptions) ([]byte, bool, error) { return nil, false, boom }
			},
			wantErr: "boom",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.arrange(t)
			output := filepath.Join(t.TempDir(), "out.json")
			err := runScope(tc.scope, output)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("run(%q) error = %v, want it to contain %q", tc.scope, err, tc.wantErr)
			}
			if _, statErr := os.Stat(output); (statErr == nil) != tc.wantReport {
				t.Errorf("run(%q) report at %s: %v, want written == %v", tc.scope, output, statErr, tc.wantReport)
			}
		})
	}
}

// TestRunSingle_EnumScope_ReturnsTheGateVerdict verifies the enums scope is
// dispatched to the enum rule and its verdict is what the run reports, through
// the seam so the case does not depend on the tree being clean.
func TestRunSingle_EnumScope_ReturnsTheGateVerdict(t *testing.T) {
	original := enumsRun
	t.Cleanup(func() { enumsRun = original })
	enumsRun = func(_ string, gapsOnly bool) ([]byte, bool, error) {
		if !gapsOnly {
			t.Errorf("enums.Run gapsOnly = false, want the flag passed through")
		}
		return []byte("{}\n"), false, nil
	}
	content, clean, err := runSingle("enums", options{gapsOnly: true})
	if err != nil || clean || string(content) != "{}\n" {
		t.Fatalf("runSingle(enums) = %q/%v/%v, want the seam's report and verdict", content, clean, err)
	}
}

// TestRunSingle_EnumRoutesScope_PassesGapsOnlyThrough verifies the route
// half of R-ENUM is dispatched to its own rule with -gaps-only passed on.
func TestRunSingle_EnumRoutesScope_PassesGapsOnlyThrough(t *testing.T) {
	original := enumRoutesRun
	t.Cleanup(func() { enumRoutesRun = original })
	enumRoutesRun = func(_ string, opts enums.RouteOptions) ([]byte, bool, error) {
		if !opts.GapsOnly {
			t.Errorf("enums.RunRoutes GapsOnly = false, want the flag passed through")
		}
		return []byte("{}\n"), true, nil
	}
	content, clean, err := runSingle(scopeEnumRoutes, options{gapsOnly: true})
	if err != nil || !clean || string(content) != "{}\n" {
		t.Fatalf("runSingle(enum-routes) = %q/%v/%v, want the seam's report and verdict", content, clean, err)
	}
}

// TestParseScope covers the happy and error paths of -scope parsing in one
// table: explicit/keyword/empty expansion to all three, single scope,
// deduplication, whitespace trimming, and rejection of unknown/garbage values
// and of the retired metadata scope wherever it is named.
func TestParseScope(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		wantCount int    // expected scope count on success
		wantFirst string // expected sole scope (single-scope cases); "" to skip
		wantErr   bool
		errSubstr string // required error substring when wantErr; "" to skip
	}{
		{name: "explicit all three", input: "structs,actions,enums", wantCount: 3},
		{name: "keyword all expands", input: "all", wantCount: 3},
		{name: "empty expands to all", input: "", wantCount: 3},
		{name: "single scope", input: "structs", wantCount: 1, wantFirst: "structs"},
		{name: "sdk scope", input: "sdk", wantCount: 1, wantFirst: "sdk"},
		{name: "enums scope", input: "enums", wantCount: 1, wantFirst: "enums"},
		{name: "enum-routes scope", input: "enum-routes", wantCount: 1, wantFirst: "enum-routes"},
		{name: "grants scope", input: "grants", wantCount: 1, wantFirst: "grants"},
		{name: "deduplicates repeats", input: "structs,structs,actions,actions", wantCount: 2},
		{name: "trims whitespace", input: " structs , actions , enums ", wantCount: 3},
		{name: "rejects the retired metadata scope", input: "metadata", wantErr: true, errSubstr: "audit_discovery_completeness"},
		{name: "rejects it after a valid scope", input: "structs, metadata", wantErr: true, errSubstr: `scope "metadata" (R-META) is retired`},
		{name: "rejects unknown token", input: "structs,unknown", wantErr: true, errSubstr: "unknown"},
		{name: "rejects garbage word", input: "foo", wantErr: true},
		{name: "rejects mixed garbage", input: "structs,bar", wantErr: true},
		{name: "rejects symbols", input: "???", wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parseScope(c.input)
			if c.wantErr {
				if err == nil {
					t.Fatalf("parseScope(%q) expected error, got nil", c.input)
				}
				if c.errSubstr != "" && !strings.Contains(err.Error(), c.errSubstr) {
					t.Errorf("parseScope(%q) error = %q, want substring %q", c.input, err, c.errSubstr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseScope(%q) unexpected error: %v", c.input, err)
			}
			if len(got) != c.wantCount {
				t.Fatalf("parseScope(%q) = %v (%d scopes), want %d", c.input, got, len(got), c.wantCount)
			}
			if c.wantFirst != "" && (len(got) != 1 || got[0] != c.wantFirst) {
				t.Errorf("parseScope(%q) = %v, want [%s]", c.input, got, c.wantFirst)
			}
		})
	}
}

// TestRunMerged_EachStream_LandsUnderItsOwnKey verifies the merged backlog
// attributes each analyzer's figures to the summary key that names its stream,
// driven through the seams with three reports whose numbers share no value.
//
// The three reports reach the merge as three byte slices of one type, and each
// decodes into a report that ignores every key it does not name, so a crossed
// pair produces a backlog with both streams simply absent rather than a parse
// failure. The only assertion that ran over this path checked that the summary
// carried each key, which it does whatever the counts are.
func TestRunMerged_EachStream_LandsUnderItsOwnKey(t *testing.T) {
	originalStructs, originalActions, originalEnums := structsRun, actionsRun, enumsRun
	t.Cleanup(func() { structsRun, actionsRun, enumsRun = originalStructs, originalActions, originalEnums })
	structsRun = func(string, bool) ([]byte, error) {
		return []byte(`{"summary":{"packages":31,"missing_input_fields":7,"missing_output_fields":11,` +
			`"extra_output_fields":13,"type_mismatches":29},"packages":[{"package":"alpha","missing_input_count":7,` +
			`"missing_output_count":11,"extra_output_count":13}]}`), nil
	}
	actionsRun = func(string, bool) ([]byte, error) {
		return []byte(`{"services":[{"service":"BetaService","packages":["beta"],` +
			`"api_methods":23,"covered_methods":20,"missing_methods":["One","Two","Three"]}]}`), nil
	}
	enumsRun = func(string, bool) ([]byte, bool, error) {
		return []byte(`{"summary":{"missing_values":17,"extra_values":19},` +
			`"packages":[{"package":"gamma","missing_values":17,"extra_values":19}]}`), true, nil
	}

	path := filepath.Join(t.TempDir(), "backlog.json")
	if err := runScope("all", path); err != nil {
		t.Fatalf("run(all): %v", err)
	}
	summary, _ := readJSONFile(t, path)["summary"].(map[string]any)

	cases := []struct {
		key  string
		want float64
	}{
		{key: "packages", want: 31},
		{key: "packages_with_gaps", want: 3},
		{key: "struct_missing_input", want: 7},
		{key: "struct_missing_output", want: 11},
		{key: "struct_extra_output", want: 13},
		{key: "struct_type_mismatches", want: 29},
		{key: "action_missing_methods", want: 3},
		{key: "enum_missing_values", want: 17},
		{key: "enum_extra_values", want: 19},
	}
	for _, testCase := range cases {
		t.Run(testCase.key, func(t *testing.T) {
			if got, _ := summary[testCase.key].(float64); got != testCase.want {
				t.Errorf("summary[%q] = %v, want %v", testCase.key, summary[testCase.key], testCase.want)
			}
		})
	}
}

// TestRunMerged_Summary_DescribesTheTreeWhateverGapsOnlySays holds the merged
// summary to the rule every stream's own summary follows: it counts the tree,
// so -gaps-only shortens packages[] and changes no count. The three streams
// are stand-ins that answer the way the real ones do, the same summary in
// both modes and a list without the clean entries under the flag.
//
// It also holds the two counts the measurement of 2026-10-31 found wrong. A
// client-go method no handler calls is one finding however many packages call
// its service, so the method BetaService misses, which three packages share,
// counts once, where the merge used to count it once per package (41 for 18
// on the tree). And the struct stream's type mismatches reach the summary,
// which carried no counter for them.
func TestRunMerged_Summary_DescribesTheTreeWhateverGapsOnlySays(t *testing.T) {
	originalStructs, originalActions, originalEnums := structsRun, actionsRun, enumsRun
	t.Cleanup(func() { structsRun, actionsRun, enumsRun = originalStructs, originalActions, originalEnums })
	structsRun = func(_ string, gapsOnly bool) ([]byte, error) {
		listed := `{"package":"alpha","missing_input_count":2,"missing_output_count":3,"extra_output_count":5}`
		if !gapsOnly {
			listed += `,{"package":"beta"},{"package":"clean"},{"package":"gamma"}`
		}
		return []byte(`{"summary":{"packages":4,"packages_with_gaps":1,"missing_input_fields":2,` +
			`"missing_output_fields":3,"extra_output_fields":5,"type_mismatches":7},"packages":[` + listed + `]}`), nil
	}
	actionsRun = func(_ string, gapsOnly bool) ([]byte, error) {
		listed := `{"service":"BetaServiceInterface","packages":["alpha","beta","gamma"],"api_methods":4,"covered_methods":3,"missing_methods":["One"]}`
		if !gapsOnly {
			listed += `,{"service":"CleanServiceInterface","packages":["clean"],"api_methods":2,"covered_methods":2}`
		}
		return []byte(`{"services":[` + listed + `]}`), nil
	}
	enumsRun = func(string, bool) ([]byte, bool, error) {
		return []byte(`{"summary":{"missing_values":0,"extra_values":0},"packages":[]}`), true, nil
	}

	summaries := map[bool]map[string]any{}
	// sequential: the two runs write the two summaries compared below, not cases of their own
	for _, gapsOnly := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "backlog.json")
		if err := run(options{scope: "all", gapsOnly: gapsOnly, outputPath: path}); err != nil {
			t.Fatalf("run(all, gaps-only %t): %v", gapsOnly, err)
		}
		summaries[gapsOnly], _ = readJSONFile(t, path)["summary"].(map[string]any)
	}
	if !reflect.DeepEqual(summaries[false], summaries[true]) {
		t.Errorf("the summary changes with -gaps-only:\nfull:      %v\ngaps-only: %v", summaries[false], summaries[true])
	}
	for _, testCase := range []struct {
		key  string
		want float64
	}{
		{key: "packages", want: 4},
		{key: "packages_with_gaps", want: 3},
		{key: "struct_type_mismatches", want: 7},
		{key: "action_missing_methods", want: 1},
	} {
		t.Run(testCase.key, func(t *testing.T) {
			if got, _ := summaries[true][testCase.key].(float64); got != testCase.want {
				t.Errorf("summary[%q] = %v, want %v", testCase.key, summaries[true][testCase.key], testCase.want)
			}
		})
	}
}

// TestRun_MetadataScope_IsRefusedNamingTheAuditThatGatesIt verifies R-META is
// retired rather than left to report: the scope, alone or in the set the
// merged backlog used to be, is refused before any analyzer runs, and the
// refusal names the command that gates discovery metadata, so whoever ran it
// out of habit learns where its four flags went.
func TestRun_MetadataScope_IsRefusedNamingTheAuditThatGatesIt(t *testing.T) {
	for _, scope := range []string{"metadata", "structs,actions,metadata,enums"} {
		t.Run(scope, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "out.json")
			err := runScope(scope, output)
			if err == nil || !strings.Contains(err.Error(), "audit_discovery_completeness") {
				t.Fatalf("run(%q) = %v, want a refusal naming audit_discovery_completeness", scope, err)
			}
			if _, statErr := os.Stat(output); statErr == nil {
				t.Errorf("run(%q) wrote a report before refusing", scope)
			}
		})
	}
}

// stubDocEndpoints replaces the oracle generator's two seams and the root, so
// a case can drive -write-doc-endpoints through main without the network or a
// live record. It returns what the generator was handed: the fetcher and the
// ref.
func stubDocEndpoints(t *testing.T, release string, built []byte) (fetcher **apidocs.Fetcher, ref *string) {
	t.Helper()
	originalRoot, originalRelease, originalBuild := repositoryRoot, releaseRef, buildDocEndpoints
	t.Cleanup(func() { repositoryRoot, releaseRef, buildDocEndpoints = originalRoot, originalRelease, originalBuild })
	root := t.TempDir()
	repositoryRoot = func(string) (string, error) { return root, nil }
	releaseRef = func(string) (string, error) { return release, nil }
	var gotFetcher *apidocs.Fetcher
	var gotRef string
	buildDocEndpoints = func(_ context.Context, f *apidocs.Fetcher, r string) ([]byte, error) {
		gotFetcher, gotRef = f, r
		return built, nil
	}
	return &gotFetcher, &gotRef
}

// TestMain_WriteDocEndpoints_WritesTheOracleAtTheRef verifies the generator
// mode end to end through the flag set: it reads at the tag of the live
// record's release unless -doc-ref names another, writes what the sweep built
// to -output, and builds its fetcher from the documentation flags, which the
// offline case shows by asking the fetcher for a page nothing cached. The root
// is a planted directory, so the cache the fetcher derives from it holds
// nothing whatever this machine has fetched before.
func TestMain_WriteDocEndpoints_WritesTheOracleAtTheRef(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		wantRef string
	}{
		{name: "the_live_records_release", wantRef: "v19.5.0-ee"},
		{name: "a_ref_the_caller_names", args: []string{"-doc-ref", "master"}, wantRef: "master"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fetcher, ref := stubDocEndpoints(t, "v19.5.0-ee", []byte("{\"schema_version\": 1}\n"))
			messages := captureFatal(t)
			output := filepath.Join(t.TempDir(), "oracle.json")
			resetFlags(t, append([]string{"-write-doc-endpoints", "-offline", "-output", output}, testCase.args...)...)

			main()

			if len(*messages) != 0 {
				t.Fatalf("main reported %v, want the oracle written", *messages)
			}
			if *ref != testCase.wantRef {
				t.Errorf("ref = %q, want %q", *ref, testCase.wantRef)
			}
			if written, err := os.ReadFile(output); err != nil || string(written) != "{\"schema_version\": 1}\n" {
				t.Errorf("output = %q, %v; want what the sweep built", written, err)
			}
			if _, err := (*fetcher).Fetch(t.Context(), "an-area-nothing-cached"); err == nil || !strings.Contains(err.Error(), "not cached and offline") {
				t.Errorf("fetching an uncached area = %v, want the offline refusal", err)
			}
		})
	}
}

// TestMain_WriteDocEndpoints_AFailure_IsFatalAndWritesNothing verifies that
// every way the generator cannot finish reaches the fatal path with what
// stopped it, and leaves the output where it was: a root it cannot find, a
// live record that names no release, a ref that is not one, a sweep that
// failed, and an output it cannot write.
func TestMain_WriteDocEndpoints_AFailure_IsFatalAndWritesNothing(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name    string
		args    []string
		arrange func(t *testing.T)
		output  func(t *testing.T) string
		want    string
	}{
		{
			name: "no_repository_root",
			arrange: func(t *testing.T) {
				t.Helper()
				repositoryRoot = func(string) (string, error) { return "", boom }
			},
			want: "find repository root: boom",
		},
		{
			name: "no_release_in_the_live_record",
			arrange: func(t *testing.T) {
				t.Helper()
				releaseRef = func(string) (string, error) { return "", boom }
			},
			want: "read the release to read the documentation at: boom",
		},
		{
			name: "a_ref_that_is_not_one",
			args: []string{"-doc-ref", "feature/x"},
			want: `"feature/x" is not a ref`,
		},
		{
			name: "a_sweep_that_failed",
			arrange: func(t *testing.T) {
				t.Helper()
				buildDocEndpoints = func(context.Context, *apidocs.Fetcher, string) ([]byte, error) { return nil, boom }
			},
			want: "boom",
		},
		{
			name: "an_output_it_cannot_write",
			output: func(t *testing.T) string {
				t.Helper()
				file := filepath.Join(t.TempDir(), "file")
				if err := os.WriteFile(file, nil, 0o600); err != nil {
					t.Fatalf("prepare the output: %v", err)
				}
				return filepath.Join(file, "oracle.json")
			},
			want: "write output",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			stubDocEndpoints(t, "v19.5.0-ee", []byte("{}\n"))
			if testCase.arrange != nil {
				testCase.arrange(t)
			}
			output := filepath.Join(t.TempDir(), "oracle.json")
			if testCase.output != nil {
				output = testCase.output(t)
			}
			messages := captureFatal(t)
			resetFlags(t, append([]string{"-write-doc-endpoints", "-output", output}, testCase.args...)...)

			main()

			if len(*messages) != 1 || !strings.Contains((*messages)[0], testCase.want) {
				t.Errorf("main reported %v, want one fatal message containing %q", *messages, testCase.want)
			}
			if _, err := os.Stat(output); err == nil {
				t.Errorf("main wrote %s, want nothing written", output)
			}
		})
	}
}

// TestMain_ValidateDocsOffline_ReportsTheOfflineReason verifies -offline
// reaches the fetcher the validation mode builds: with a planted root whose one
// citation is cached nowhere, the run fails the gate and the report says the
// doc is not cached rather than naming a download failure.
//
// It is driven from main rather than from the mode, because refresh and offline
// are crossable twice over, in the argument list main passes and in the
// options literal the mode builds, and only a run that starts at the flag set
// holds both. Either crossing leaves the citation reported stale all the same,
// for a different reason and after six attempts at gitlab.com, which is what a
// test asserting staleness alone cannot tell apart.
func TestMain_ValidateDocsOffline_ReportsTheOfflineReason(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cmd/audit_1to1/main.go": "package main // see doc/api/delta.md",
	})
	original := repositoryRoot
	t.Cleanup(func() { repositoryRoot = original })
	repositoryRoot = func(string) (string, error) { return root, nil }
	messages := captureFatal(t)

	output := filepath.Join(t.TempDir(), "docs.json")
	resetFlags(t, "-validate-docs", "-offline", "-output", output)
	main()

	if len(*messages) != 1 || !strings.Contains((*messages)[0], "stale doc/api citations found") {
		t.Fatalf("main reported %v, want the stale-citation gate", *messages)
	}
	stale, _ := readJSONFile(t, output)["stale"].([]any)
	if len(stale) != 1 {
		t.Fatalf("report stale = %v, want the one citation", stale)
	}
	entry, _ := stale[0].(map[string]any)
	if area, _ := entry["area"].(string); area != "delta" {
		t.Errorf("stale area = %v, want delta", entry["area"])
	}
	if reason, _ := entry["error"].(string); !strings.Contains(reason, "not cached and offline") {
		t.Errorf("stale reason = %v, want the offline refusal", entry["error"])
	}
}

// TestMain_ValidateDocs_ReadsTheCitedPagesAtTheRef verifies -validate-docs
// reads the cited pages through the repository files API at a ref, master
// unless -doc-ref names another, rather than through the raw web route the
// shared fetcher defaults to, which answered a weekly sweep with HTTP 429. The
// cache each fetcher keeps says which one ran, so each case caches the cited
// page where one of them would look and runs offline: a page cached under the
// ref passes, and the same page cached where the raw route's fetcher keeps it
// is a stale citation, since nothing reads there any more. A -doc-ref that is
// not a ref is refused before anything is read.
func TestMain_ValidateDocs_ReadsTheCitedPagesAtTheRef(t *testing.T) {
	tests := []struct {
		name string
		// cached is where under the root the cited page is cached, relative
		// to the fetchers' shared cache directory name.
		cached    string
		args      []string
		wantFatal string
	}{
		{name: "master by default", cached: "@master"},
		{name: "the ref -doc-ref names", cached: "@v19.5.0-ee", args: []string{"-doc-ref", "v19.5.0-ee"}},
		{name: "the raw route's cache is not read", cached: "", wantFatal: "stale doc/api citations found"},
		{name: "another ref's cache is not read", cached: "@v19.5.0-ee", wantFatal: "stale doc/api citations found"},
		{name: "a doc-ref that is not a ref is refused", cached: "@master", args: []string{"-doc-ref", "not a ref"}, wantFatal: `"not a ref" is not a ref this can read doc/api at`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeTree(t, root, map[string]string{"cmd/audit_1to1/main.go": "package main // see doc/api/delta.md"})
			cache := apidocs.CacheDir(root) + tt.cached
			writeTree(t, cache, map[string]string{"delta.md": "# Delta API\n"})
			original := repositoryRoot
			t.Cleanup(func() { repositoryRoot = original })
			repositoryRoot = func(string) (string, error) { return root, nil }
			messages := captureFatal(t)

			output := filepath.Join(t.TempDir(), "docs.json")
			resetFlags(t, append([]string{"-validate-docs", "-offline", "-output", output}, tt.args...)...)
			main()

			if tt.wantFatal == "" {
				if len(*messages) != 0 {
					t.Fatalf("main reported %v, want every citation read from %s", *messages, cache)
				}
				if ok, _ := readJSONFile(t, output)["ok"].(float64); ok != 1 {
					t.Errorf("report ok = %v, want the one cited page", ok)
				}
				return
			}
			if len(*messages) != 1 || !strings.Contains((*messages)[0], tt.wantFatal) {
				t.Errorf("main reported %v, want one fatal message containing %q", *messages, tt.wantFatal)
			}
		})
	}
}

// TestRunSingle_PathsScope_PassesTheEndpointSwitchThrough verifies the wiring
// of the dimension that reads the recorded requests: the flag decides whether
// the documentation comparison runs at all, and the scope's own verdict is
// what the run reports. The shard directory is the same shape of input one
// field along: an end-to-end record exists only after a Docker session wrote
// one, so a run that named none must be handed the empty string and not a path
// it might read.
func TestRunSingle_PathsScope_PassesTheEndpointSwitchThrough(t *testing.T) {
	original := pathsRun
	t.Cleanup(func() { pathsRun = original })
	var got paths.Options
	pathsRun = func(_ string, opts paths.Options) ([]byte, bool, error) {
		got = opts
		return []byte("{}\n"), true, nil
	}

	cases := []struct {
		name      string
		endpoints bool
		e2eCalls  string
	}{
		{name: "without -check-endpoints", endpoints: false},
		{name: "with -check-endpoints", endpoints: true},
		{name: "with -e2e-calls", endpoints: false, e2eCalls: "/tmp/e2e-calls"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got = paths.Options{}

			content, clean, err := runSingle(scopePaths,
				options{gapsOnly: true, endpoints: testCase.endpoints, e2eCalls: testCase.e2eCalls})

			if err != nil || !clean || string(content) != "{}\n" {
				t.Fatalf("runSingle(paths) = %q/%v/%v, want the seam's report and verdict", content, clean, err)
			}
			if !got.GapsOnly {
				t.Error("runSingle(paths) did not pass -gaps-only through")
			}
			if got.CheckEndpoints != testCase.endpoints {
				t.Errorf("runSingle(paths) CheckEndpoints = %v, want %v", got.CheckEndpoints, testCase.endpoints)
			}
			if got.E2ECallsDir != testCase.e2eCalls {
				t.Errorf("runSingle(paths) e2e calls = %q, want %q", got.E2ECallsDir, testCase.e2eCalls)
			}
		})
	}
}

// TestRunSingle_UnknownScope verifies the single-scope dispatcher refuses a
// scope name it does not know instead of running nothing silently, and that a
// refusal reports the gate as failed rather than clean.
func TestRunSingle_UnknownScope(t *testing.T) {
	_, clean, err := runSingle("bogus", options{})
	if err == nil {
		t.Fatal("expected error for unknown scope")
	}
	if !strings.Contains(err.Error(), "unknown scope") {
		t.Errorf("error should mention 'unknown scope', got: %v", err)
	}
	if clean {
		t.Error("an unknown scope reported a clean gate")
	}
}

// TestRunStructs_TheEntityJudge_ReachesTheStructsScopeOrFailsTheRun verifies
// the seam issue 1881 added: the structs scope is run with the judge the paths
// scope builds from GitLab's record, and a judge that cannot be built fails
// the run rather than leaving every missing field unjudged.
func TestRunStructs_TheEntityJudge_ReachesTheStructsScopeOrFailsTheRun(t *testing.T) {
	answer := structs.EntityJudgment{Verdict: structs.EntityNotSent}
	cases := []struct {
		name     string
		judgeErr error
		wantErr  string
	}{
		{name: "a judge built from the record", wantErr: ""},
		{name: "a record that cannot be read", judgeErr: errors.New("no record"), wantErr: "judge the output fields against GitLab's record: no record"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			originalJudge, originalJudged := entityJudge, structsJudged
			t.Cleanup(func() { entityJudge, structsJudged = originalJudge, originalJudged })
			entityJudge = func(string) (structs.EntityJudge, error) {
				if testCase.judgeErr != nil {
					return nil, testCase.judgeErr
				}
				return func(string, string, string) structs.EntityJudgment { return answer }, nil
			}
			var got structs.EntityJudgment
			structsJudged = func(root string, gapsOnly bool, judge structs.EntityJudge) ([]byte, error) {
				got = judge("pkg", "Output", "field")
				return []byte(fmt.Sprintf("%s %t", root, gapsOnly)), nil
			}

			content, err := runStructs("/root", true)

			if testCase.wantErr != "" {
				if err == nil || err.Error() != testCase.wantErr || content != nil {
					t.Fatalf("runStructs() = (%q, %v), want no report and %q", content, err, testCase.wantErr)
				}
				return
			}
			if err != nil || string(content) != "/root true" || got != answer {
				t.Errorf("runStructs() = (%q, %v) with the judge answering %+v; want the scope run on /root, gaps only, with the judge", content, err, got)
			}
		})
	}
}

// TestIsMergedScope_Combinations_MatchOnlyTheMergedSet verifies the merged
// backlog runs for exactly the three merged streams. Adding the sdk scope made
// a count-based test wrong: structs,actions,sdk also has three entries and
// must not be merged.
func TestIsMergedScope_Combinations_MatchOnlyTheMergedSet(t *testing.T) {
	cases := []struct {
		name   string
		scopes []string
		want   bool
	}{
		{name: "the_merged_set", scopes: []string{"actions", "enums", "structs"}, want: true},
		{name: "pair_without_enums", scopes: []string{"actions", "structs"}, want: false},
		{name: "set_with_sdk_substituted", scopes: []string{"actions", "sdk", "structs"}, want: false},
		{name: "all_four", scopes: []string{"actions", "enums", "sdk", "structs"}, want: false},
		{name: "single", scopes: []string{"sdk"}, want: false},
		{name: "empty", scopes: nil, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isMergedScope(tc.scopes); got != tc.want {
				t.Errorf("isMergedScope(%v) = %v, want %v", tc.scopes, got, tc.want)
			}
		})
	}
}

// readJSONFile decodes the JSON document at path into a generic map.
func readJSONFile(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc map[string]any
	if unmarshalErr := json.Unmarshal(data, &doc); unmarshalErr != nil {
		t.Fatalf("%s is not JSON: %v", path, unmarshalErr)
	}
	return doc
}

// keysOf lists a decoded object's keys for failure messages.
func keysOf(doc map[string]any) []string {
	keys := make([]string, 0, len(doc))
	for k := range doc {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// TestRun_ScopeSelection_RejectsUnsupportedScopes verifies the two refusals
// before any analyzer runs: an unknown scope name and a two-scope
// combination, which the merged backlog cannot represent.
func TestRun_ScopeSelection_RejectsUnsupportedScopes(t *testing.T) {
	cases := []struct {
		name    string
		scope   string
		wantErr string
	}{
		{name: "unknown_scope", scope: "bogus", wantErr: `invalid scope "bogus"`},
		{name: "two_scopes", scope: "structs,actions", wantErr: "other combinations are not supported"},
		{name: "three_scopes_that_are_not_the_merged_set", scope: "structs,actions,sdk", wantErr: "other combinations are not supported"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := runScope(tc.scope, filepath.Join(t.TempDir(), "out.json"))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("run(%q) error = %v, want it to contain %q", tc.scope, err, tc.wantErr)
			}
		})
	}
}

// TestRun_EachScope_WritesItsReportShape runs the single-scope reports and
// the merged backlog through the seam against the real tree and checks each
// lands in its file in the analyzer's native shape: the struct report names
// the client-go path, the action report lists services, the enum report
// lists packages under the client-go path, the sdk report carries the enum
// fields beside its services, and the merged backlog carries the note and
// the per-stream summary, which is the same with and without -gaps-only and
// counts what each stream's own report counts. A write failure surfaces as
// such.
func TestRun_EachScope_WritesItsReportShape(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name     string
		scope    string
		wantKeys []string
	}{
		{name: "structs", scope: "structs", wantKeys: []string{"schema_version", "client_go_path", "summary", "packages"}},
		{name: "actions", scope: "actions", wantKeys: []string{"schema_version", "client_go_path", "summary", "services"}},
		{name: "enums", scope: "enums", wantKeys: []string{"schema_version", "client_go_path", "summary", "packages"}},
		{name: "sdk", scope: "sdk", wantKeys: []string{"schema_version", "client_go_path", "summary", "services", "graphql_operations", "enum_fields", "option_structs", "upstream_waits", "captures", "identifiers"}},
		{name: "merged", scope: "all", wantKeys: []string{"schema_version", "note", "summary", "packages"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.scope+".json")
			if err := runScope(tc.scope, path); err != nil {
				t.Fatalf("run(%q): %v", tc.scope, err)
			}
			doc := readJSONFile(t, path)
			for _, key := range tc.wantKeys {
				if _, ok := doc[key]; !ok {
					t.Errorf("%s report lacks %q (keys %v)", tc.scope, key, keysOf(doc))
				}
			}
			if v, _ := doc["schema_version"].(float64); v != 1 {
				t.Errorf("%s schema_version = %v, want 1", tc.scope, doc["schema_version"])
			}
		})
	}

	t.Run("merged_summary_carries_every_stream", func(t *testing.T) {
		checkMergedSummaryKeys(t, readJSONFile(t, filepath.Join(dir, "all.json")))
	})

	t.Run("merged_summary_counts_what_the_streams_count_in_both_modes", func(t *testing.T) {
		checkMergedSummaryOnTheTree(t, dir)
	})

	t.Run("write_failure", func(t *testing.T) {
		err := runScope("actions", dir)
		if err == nil || !strings.HasPrefix(err.Error(), "write output: ") {
			t.Fatalf("run to a directory path = %v, want a write output error", err)
		}
	})
}

// checkMergedSummaryKeys holds a merged backlog to carrying the summary key
// of each stream, no key of the retired R-META stream, and the backlog note.
func checkMergedSummaryKeys(t *testing.T, doc map[string]any) {
	t.Helper()
	summary, _ := doc["summary"].(map[string]any)
	for _, key := range []string{"packages", "packages_with_gaps", "struct_missing_input", "struct_type_mismatches", "action_missing_methods", "enum_missing_values", "enum_extra_values"} {
		t.Run(key, func(t *testing.T) {
			if _, ok := summary[key]; !ok {
				t.Errorf("merged summary lacks %q (keys %v)", key, keysOf(summary))
			}
		})
	}
	for key := range summary {
		if strings.HasPrefix(key, "meta_") {
			t.Errorf("merged summary still carries the retired R-META key %q", key)
		}
	}
	if note, _ := doc["note"].(string); !strings.HasPrefix(note, "Merged 1:1 audit backlog.") {
		t.Errorf("merged note = %q, want the backlog note", note)
	}
}

// checkMergedSummaryOnTheTree holds the merged summary dir's gaps-only
// backlog carries to the one a full run writes, and each of its counts to the
// count the stream that owns it reports in dir: a summary that summed
// packages[] would read fewer packages and type mismatches under -gaps-only,
// and one that summed the actions of every package would count a method once
// per package that calls its service, 41 for the 18 the actions stream lists
// on the tree of 2026-10-31.
func checkMergedSummaryOnTheTree(t *testing.T, dir string) {
	t.Helper()
	full := filepath.Join(t.TempDir(), "full.json")
	if err := run(options{scope: "all", outputPath: full}); err != nil {
		t.Fatalf("run(all) without -gaps-only: %v", err)
	}
	merged, _ := readJSONFile(t, filepath.Join(dir, "all.json"))["summary"].(map[string]any)
	if fullSummary, _ := readJSONFile(t, full)["summary"].(map[string]any); !reflect.DeepEqual(merged, fullSummary) {
		t.Errorf("the merged summary changes with -gaps-only:\nfull:      %v\ngaps-only: %v", fullSummary, merged)
	}
	streams := map[string]map[string]any{}
	for _, scope := range []string{"structs", "actions", "enums"} {
		streams[scope], _ = readJSONFile(t, filepath.Join(dir, scope+".json"))["summary"].(map[string]any)
	}
	for _, testCase := range []struct{ key, scope, streamKey string }{
		{key: "packages", scope: "structs", streamKey: "packages"},
		{key: "struct_missing_input", scope: "structs", streamKey: "missing_input_fields"},
		{key: "struct_missing_output", scope: "structs", streamKey: "missing_output_fields"},
		{key: "struct_extra_output", scope: "structs", streamKey: "extra_output_fields"},
		{key: "struct_type_mismatches", scope: "structs", streamKey: "type_mismatches"},
		{key: "action_missing_methods", scope: "actions", streamKey: "missing_methods"},
		{key: "enum_missing_values", scope: "enums", streamKey: "missing_values"},
		{key: "enum_extra_values", scope: "enums", streamKey: "extra_values"},
	} {
		t.Run(testCase.key, func(t *testing.T) {
			if got, want := merged[testCase.key], streams[testCase.scope][testCase.streamKey]; got != want || got == nil {
				t.Errorf("merged %s = %v, want the %v the %s stream reports as %s", testCase.key, got, want, testCase.scope, testCase.streamKey)
			}
		})
	}
}

// TestValidateDocs_Outcomes_ReportAndGate verifies the -validate-docs seam:
// with every cited doc cached the report is written and the gate passes,
// with nothing cached the report is still written and the gate fails naming
// the stale citations, an unwritable output fails as a write error, and a
// root without the auditor source fails the scan itself.
func TestValidateDocs_Outcomes_ReportAndGate(t *testing.T) {
	root, err := cmdutil.RepositoryRoot(".")
	if err != nil {
		t.Fatalf("repo root: %v", err)
	}
	areas, err := scanDocCitations(root)
	if err != nil {
		t.Fatalf("scanDocCitations: %v", err)
	}
	seededCache := func(t *testing.T) string {
		t.Helper()
		cache := t.TempDir()
		for _, a := range areas {
			if writeErr := os.WriteFile(filepath.Join(cache, a+".md"), []byte("# "+a), 0o600); writeErr != nil {
				t.Fatal(writeErr)
			}
		}
		return cache
	}
	reportFile := func(t *testing.T) string {
		t.Helper()
		return filepath.Join(t.TempDir(), "docs.json")
	}

	cases := []struct {
		name       string
		root       string
		cache      func(t *testing.T) string
		output     func(t *testing.T) string
		wantErr    string
		wantReport bool
	}{
		{name: "all_cached_passes", root: root, cache: seededCache, output: reportFile, wantReport: true},
		{
			name: "nothing_cached_fails_the_gate", root: root,
			cache: func(t *testing.T) string {
				t.Helper()
				return t.TempDir()
			}, output: reportFile,
			wantErr: "stale doc/api citations found", wantReport: true,
		},
		{
			name: "unwritable_output", root: root, cache: seededCache,
			output: func(t *testing.T) string {
				t.Helper()
				return t.TempDir()
			},
			wantErr: "write output: ",
		},
		{
			name: "root_without_auditor_source", root: filepath.Join(t.TempDir(), "absent"),
			cache: func(t *testing.T) string {
				t.Helper()
				return t.TempDir()
			}, output: reportFile,
			wantErr: "scan doc citations: ",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fetcher := apidocs.New(tc.root, apidocs.Options{Offline: true, CacheDir: tc.cache(t)})
			output := tc.output(t)
			validateErr := validateDocs(context.Background(), tc.root, output, fetcher)
			if tc.wantErr == "" {
				if validateErr != nil {
					t.Fatalf("validateDocs: %v", validateErr)
				}
			} else if validateErr == nil || !strings.Contains(validateErr.Error(), tc.wantErr) {
				t.Fatalf("validateDocs error = %v, want it to contain %q", validateErr, tc.wantErr)
			}
			if !tc.wantReport {
				return
			}
			doc := readJSONFile(t, output)
			if checked, _ := doc["checked"].(float64); int(checked) != len(areas) {
				t.Errorf("report checked = %v, want %d cited areas", doc["checked"], len(areas))
			}
		})
	}
}
