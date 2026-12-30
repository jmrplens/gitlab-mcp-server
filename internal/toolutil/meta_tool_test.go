// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// meta_tool_test.go tests the generic meta-tool dispatch infrastructure:
// UnmarshalParams, WrapAction, WrapVoidAction, MakeMetaHandler,
// defaultFormatResult, ValidActionsString, MetaToolSchema,
// Route, DestructiveRoute, DeriveAnnotations,
// and composite wrappers (RouteAction, RouteVoidAction,
// RouteActionWithRequest, DestructiveAction, DestructiveVoidAction,
// DestructiveActionWithRequest).
package toolutil

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/elicitation"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/sourcewalk"
)

// Helpers.

// testInput defines parameters for the test operation.
type testInput struct {
	Name string `json:"name"`
	ID   int    `json:"id"`
}

// routeRequestTestInput avoids sharing schema cache state with testInput.
type routeRequestTestInput struct {
	Name string `json:"name"`
	ID   int    `json:"id"`
}

// destructiveFuncTestInput avoids sharing schema cache state with testInput.
type destructiveFuncTestInput struct {
	Name string `json:"name"`
	ID   int    `json:"id"`
}

// testInt64Input defines parameters for the test int64 operation.
type testInt64Input struct {
	ProjectID StringOrInt `json:"project_id"`
	MRIID     int64       `json:"merge_request_iid"`
	Message   string      `json:"message,omitempty"`
}

// testAliasInput defines parameters used to verify common LLM-facing aliases
// are normalized before typed meta-tool input decoding.
type testAliasInput struct {
	Query        string      `json:"query"`
	MRIID        int64       `json:"merge_request_iid"`
	ProjectID    StringOrInt `json:"project_id"`
	LinkURL      string      `json:"link_url"`
	Labels       string      `json:"labels"`
	SourceBranch string      `json:"source_branch"`
	TargetBranch string      `json:"target_branch"`
	Environment  string      `json:"environment_scope"`
	AutoMerge    bool        `json:"auto_merge"`
	Variables    []string    `json:"variables,omitempty"`
}

// testProjectPathInput defines parameters for the test project path operation.
type testProjectPathInput struct {
	ProjectPath string `json:"project_path"`
}

// testGroupPathInput defines parameters for the test group path operation.
type testGroupPathInput struct {
	GroupPath string `json:"group_path"`
}

// testFullPathInput defines parameters for the test full path operation.
type testFullPathInput struct {
	FullPath string `json:"full_path"`
}

// testPausedInput defines parameters for the test paused operation.
type testPausedInput struct {
	Paused bool `json:"paused"`
}

// testPackageFilePathInput defines parameters for the test package file path operation.
type testPackageFilePathInput struct {
	Path     string `json:"path"`
	Filename string `json:"filename"`
}

type testAccessEntry struct {
	AccessLevel       *int   `json:"access_level,omitempty"`
	RequiredApprovals *int64 `json:"required_approvals,omitempty"`
}

type testStructuredInput struct {
	PushAccessLevel    int               `json:"push_access_level,omitempty"`
	DeployAccessLevels []testAccessEntry `json:"deploy_access_levels,omitempty"`
	ApprovalRules      []testAccessEntry `json:"approval_rules,omitempty"`
}

type testPaginationInput struct {
	First int `json:"first,omitempty"`
}

type testNoteInput struct {
	NoteID int `json:"note_id"`
}

// testRequiredInput defines parameters for the test required operation.
type testRequiredInput struct {
	Name string `json:"name" jsonschema:"Resource name,required"`
}

// testOutput represents the response from the test operation.
type testOutput struct {
	Result string `json:"result"`
}

// UnmarshalParams tests.

// TestUnmarshalParams verifies successful round-trip from map → JSON → struct.
func TestUnmarshalParams(t *testing.T) {
	params := map[string]any{"name": "proj", "id": float64(42)}
	got, err := UnmarshalParams[testInput](params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Name != "proj" || got.ID != 42 {
		t.Errorf("got %+v, want {Name:proj ID:42}", got)
	}
}

// TestUnmarshalParams_InvalidType verifies UnmarshalParams returns an error
// when the params map contains a value incompatible with the target type.
func TestUnmarshalParams_InvalidType(t *testing.T) {
	params := map[string]any{"id": "not-a-number"}
	_, err := UnmarshalParams[testInput](params)
	if err == nil {
		t.Fatal("expected error for type mismatch, got nil")
	}
}

// TestUnmarshalParams_CoercesStringToInt64 verifies that numeric strings
// like "17" are coerced to int64 values, fixing the common LLM behavior
// of sending numbers as JSON strings.
func TestUnmarshalParams_CoercesStringToInt64(t *testing.T) {
	params := map[string]any{
		"project_id":        "42",
		"merge_request_iid": "17",
		"message":           "merge commit",
	}
	got, err := UnmarshalParams[testInt64Input](params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ProjectID.String() != "42" {
		t.Errorf("ProjectID = %q, want %q", got.ProjectID, "42")
	}
	if got.MRIID != 17 {
		t.Errorf("MRIID = %d, want 17", got.MRIID)
	}
	if got.Message != "merge commit" {
		t.Errorf("Message = %q, want %q", got.Message, "merge commit")
	}
}

// TestUnmarshalParams_CoercionNotNeeded verifies that params with correct
// types (numbers as numbers) still work without coercion.
func TestUnmarshalParams_CoercionNotNeeded(t *testing.T) {
	params := map[string]any{
		"project_id":        float64(42),
		"merge_request_iid": float64(17),
	}
	got, err := UnmarshalParams[testInt64Input](params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.MRIID != 17 {
		t.Errorf("MRIID = %d, want 17", got.MRIID)
	}
}

// TestUnmarshalParams_CoercionInvalidString verifies that non-numeric strings
// in int64 fields still produce an error after coercion retry.
func TestUnmarshalParams_CoercionInvalidString(t *testing.T) {
	params := map[string]any{
		"project_id":        "my-project",
		"merge_request_iid": "not-a-number",
	}
	_, err := UnmarshalParams[testInt64Input](params)
	if err == nil {
		t.Fatal("expected error for non-numeric string in int64 field")
	}
}

// TestUnmarshalParams_NormalizesCommonAliases verifies that common aliases
// used by LLMs are normalized before strict JSON decoding.
//
// The test sends search, mr_iid, project_path, link, from/to branch aliases,
// environment, legacy auto-merge wording, and scalar variables. It asserts the
// decoded struct receives the canonical fields and normalized collection forms.
func TestUnmarshalParams_NormalizesCommonAliases(t *testing.T) {
	params := map[string]any{
		"search":                       "bug",
		"mr_iid":                       "17",
		"project_path":                 "group/project",
		"link":                         "https://example.test",
		"labels":                       []any{"bug", "urgent"},
		"from":                         "feature",
		"to":                           "main",
		"environment":                  "production",
		"merge_when_pipeline_succeeds": true,
		"variables":                    "DEPLOY_ENV=prod",
	}

	got, err := UnmarshalParams[testAliasInput](params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Query != "bug" || got.MRIID != 17 || got.ProjectID.String() != "group/project" {
		t.Fatalf("basic aliases = %+v, want query bug, MR 17, project group/project", got)
	}
	if got.LinkURL != "https://example.test" || got.Labels != "bug,urgent" {
		t.Fatalf("link/labels aliases = %+v, want link_url and CSV labels", got)
	}
	if got.SourceBranch != "feature" || got.TargetBranch != "main" {
		t.Fatalf("branch aliases = %+v, want feature -> main", got)
	}
	if got.Environment != "production" || !got.AutoMerge {
		t.Fatalf("environment/auto_merge aliases = %+v", got)
	}
	if len(got.Variables) != 1 || got.Variables[0] != "DEPLOY_ENV=prod" {
		t.Fatalf("variables = %#v, want single-item string slice", got.Variables)
	}
}

// TestUnmarshalParams_CanonicalAliasesWin verifies runtime alias normalization
// removes an alias when the canonical field is already present.
func TestUnmarshalParams_CanonicalAliasesWin(t *testing.T) {
	got, err := UnmarshalParams[testAliasInput](map[string]any{
		"query":  "canonical",
		"search": "alias",
	})
	if err != nil {
		t.Fatalf("UnmarshalParams() error = %v", err)
	}
	if got.Query != "canonical" {
		t.Fatalf("Query = %q, want canonical", got.Query)
	}
}

// TestUnmarshalParams_NormalizesActiveAndFilePathAliases verifies runtime-only
// alias branches used by package and schedule style actions.
func TestUnmarshalParams_NormalizesActiveAndFilePathAliases(t *testing.T) {
	paused, err := UnmarshalParams[testPausedInput](map[string]any{"active": false})
	if err != nil {
		t.Fatalf("UnmarshalParams(active) error = %v", err)
	}
	if !paused.Paused {
		t.Fatal("Paused = false, want true when active=false")
	}

	path, err := UnmarshalParams[testPackageFilePathInput](map[string]any{"file_path": "packages/npm/package.tgz"})
	if err != nil {
		t.Fatalf("UnmarshalParams(file_path) error = %v", err)
	}
	if path.Path != "packages/npm" || path.Filename != "package.tgz" {
		t.Fatalf("path = %+v, want packages/npm + package.tgz", path)
	}
}

// TestUnmarshalParams_CoercesStructuredAccessLevelShapes verifies that UnmarshalParams
// coerces human-readable access-level names to their integer codes across scalar fields,
// nested object fields (deploy_access_levels), and object arrays (approval_rules).
func TestUnmarshalParams_CoercesStructuredAccessLevelShapes(t *testing.T) {
	got, err := UnmarshalParams[testStructuredInput](map[string]any{
		"push_access_level":    "Maintainer",
		"deploy_access_levels": map[string]any{"group_access_level": "Developer"},
		"approval_rules":       []any{map[string]any{"access_level": "Maintainer", "required_approval_count": 1}},
	})
	if err != nil {
		t.Fatalf("UnmarshalParams() error = %v", err)
	}
	if got.PushAccessLevel != 40 {
		t.Fatalf("PushAccessLevel = %d, want 40", got.PushAccessLevel)
	}
	if len(got.DeployAccessLevels) != 1 || got.DeployAccessLevels[0].AccessLevel == nil || *got.DeployAccessLevels[0].AccessLevel != 30 {
		t.Fatalf("DeployAccessLevels = %+v, want developer access level", got.DeployAccessLevels)
	}
	if len(got.ApprovalRules) != 1 || got.ApprovalRules[0].AccessLevel == nil || *got.ApprovalRules[0].AccessLevel != 40 || got.ApprovalRules[0].RequiredApprovals == nil || *got.ApprovalRules[0].RequiredApprovals != 1 {
		t.Fatalf("ApprovalRules = %+v, want maintainer required approval", got.ApprovalRules)
	}
}

// TestGitLabRoleAccessLevel_RejectsOutOfRangeIntegers verifies gitLabRoleAccessLevel
// rejects values that overflow the valid access-level range (oversized strings, ints,
// and floats) while still accepting an in-range numeric string.
func TestGitLabRoleAccessLevel_RejectsOutOfRangeIntegers(t *testing.T) {
	oversized := []struct {
		name  string
		value any
	}{
		{"max_int64_string", "9223372036854775807"},
		{"int64_two_pow_62", int64(1 << 62)},
		{"float64_1e20", float64(1e20)},
		// A role plus 2^32 truncates to the role itself when narrowed to a
		// 32-bit int, so a conversion would admit it as Developer there.
		{"developer_plus_two_pow_32_string", "4294967326"},
		{"developer_plus_two_pow_32_int64", int64(1<<32 + 30)},
		{"developer_plus_two_pow_32_float64", float64(1<<32 + 30)},
		{"float64_positive_infinity", math.Inf(1)},
		{"float64_nan", math.NaN()},
	}
	for _, tc := range oversized {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := gitLabRoleAccessLevel(tc.value); ok {
				t.Fatalf("gitLabRoleAccessLevel(%v) = %d, true; want rejected", tc.value, got)
			}
		})
	}

	if got, ok := gitLabRoleAccessLevel("60"); !ok || got != 60 {
		t.Fatalf("gitLabRoleAccessLevel(60) = %d, %t; want 60, true", got, ok)
	}
}

// TestUnmarshalParams_CoercesPaginationBoolean verifies that UnmarshalParams maps a
// boolean pagination flag (first=true) to the default page size rather than failing to
// decode it into the integer pagination field.
func TestUnmarshalParams_CoercesPaginationBoolean(t *testing.T) {
	got, err := UnmarshalParams[testPaginationInput](map[string]any{"first": true})
	if err != nil {
		t.Fatalf("UnmarshalParams() error = %v", err)
	}
	if got.First != 100 {
		t.Fatalf("First = %d, want 100", got.First)
	}
}

// TestUnmarshalParams_DropsDiscussionIDWhenNoteIDIsCanonical verifies that UnmarshalParams
// keeps the canonical note_id and drops a conflicting discussion_id so the decoded input
// carries only the authoritative identifier.
func TestUnmarshalParams_DropsDiscussionIDWhenNoteIDIsCanonical(t *testing.T) {
	got, err := UnmarshalParams[testNoteInput](map[string]any{"note_id": 44, "discussion_id": "abc123"})
	if err != nil {
		t.Fatalf("UnmarshalParams() error = %v", err)
	}
	if got.NoteID != 44 {
		t.Fatalf("NoteID = %d, want 44", got.NoteID)
	}
}

// TestRouteFunc_HandlerPaths verifies RouteFunc executes typed handlers and
// returns decode errors before invoking them when parameters are invalid.
func TestRouteFunc_HandlerPaths(t *testing.T) {
	type routeInput struct {
		Name string `json:"name" jsonschema:"Name,required"`
		ID   int    `json:"id"`
	}
	type routeOutput struct {
		Message string `json:"message"`
	}

	called := false
	route := RouteFunc(func(_ context.Context, input routeInput) (routeOutput, error) {
		called = true
		return routeOutput{Message: input.Name}, nil
	})
	if route.Destructive || route.InputSchema == nil || route.OutputSchema == nil {
		t.Fatalf("route metadata = %+v, want non-destructive route with schemas", route)
	}

	result, err := route.Handler(context.Background(), map[string]any{"name": "project", "id": 7})
	if err != nil {
		t.Fatalf("RouteFunc handler error = %v", err)
	}
	if !called {
		t.Fatal("RouteFunc handler did not invoke typed function")
	}
	out, ok := result.(routeOutput)
	if !ok || out.Message != "project" {
		t.Fatalf("RouteFunc result = %#v, want routeOutput message", result)
	}

	called = false
	if _, err = route.Handler(context.Background(), map[string]any{"id": "not-a-number"}); err == nil {
		t.Fatal("RouteFunc handler error = nil, want decode error")
	}
	if called {
		t.Fatal("RouteFunc invoked typed function after decode error")
	}
}

// TestJSONFieldReflectionHelpers verifies required-field and JSON field-name
// reflection handles embedded structs, anonymous pointers, ignored fields, and
// non-struct inputs.
func TestJSONFieldReflectionHelpers(t *testing.T) {
	type embeddedRequired struct {
		EmbeddedName string `json:"embedded_name" jsonschema:"Embedded name,required"`
	}
	type namedInput struct {
		*embeddedRequired
		Plain      string `jsonschema:"Plain,required"`
		Tagged     string `json:"tagged,omitempty" jsonschema:"Tagged, required"`
		Ignored    string `json:"-" jsonschema:"Ignored,required"`
		_          string
		Anonymous  struct{ Value string }
		StringList []string `json:"string_list,omitempty"`
	}

	required := requiredJSONFieldNames(reflect.TypeFor[namedInput]())
	if !reflect.DeepEqual(required, []string{"Plain", "embedded_name", "tagged"}) {
		t.Fatalf("requiredJSONFieldNames() = %#v", required)
	}
	if got := requiredJSONFieldNames(reflect.TypeFor[*namedInput]()); !reflect.DeepEqual(got, required) {
		t.Fatalf("requiredJSONFieldNames(pointer) = %#v, want %#v", got, required)
	}
	if got := requiredJSONFieldNames(reflect.TypeFor[int]()); got != nil {
		t.Fatalf("requiredJSONFieldNames(non-struct) = %#v, want nil", got)
	}

	fields := jsonFieldNames(reflect.TypeFor[namedInput]())
	for _, want := range []string{"embedded_name", "Plain", "tagged", "Anonymous", "string_list"} {
		t.Run(want, func(t *testing.T) {
			if _, ok := fields[want]; !ok {
				t.Fatalf("jsonFieldNames() missing %q in %#v", want, fields)
			}
		})
	}
	for _, unwanted := range []string{"-", "_"} {
		t.Run(unwanted, func(t *testing.T) {
			if _, ok := fields[unwanted]; ok {
				t.Fatalf("jsonFieldNames() contains %q in %#v", unwanted, fields)
			}
		})
	}
	if got := jsonFieldNames(reflect.TypeFor[string]()); got != nil {
		t.Fatalf("jsonFieldNames(non-struct) = %#v, want nil", got)
	}
	if got := jsonFieldNames(nil); got != nil {
		t.Fatalf("jsonFieldNames(nil) = %#v, want nil", got)
	}

	// Pointer-to-struct is dereferenced in the for-loop body to expose the
	// underlying struct fields. The result must match the direct value.
	direct := jsonFieldNames(reflect.TypeFor[namedInput]())
	viaPtr := jsonFieldNames(reflect.TypeFor[*namedInput]())
	if !reflect.DeepEqual(direct, viaPtr) {
		t.Fatalf("jsonFieldNames() = direct:%#v viaPtr:%#v, want equal", direct, viaPtr)
	}

	// Empty struct has no JSON field names and so the alias normalizer
	// returns the params untouched. This covers the "len(fields) == 0"
	// branch inside normalizeParamAliases.
	type emptyInput struct{}
	gotParams := normalizeParamAliases(map[string]any{"alias": "x"}, reflect.TypeFor[emptyInput]())
	if gotParams["alias"] != "x" {
		t.Fatalf("normalizeParamAliases(empty struct) = %v, want alias:x untouched", gotParams)
	}

	fieldTypes := jsonFieldTypes(reflect.TypeFor[*namedInput]())
	if fieldTypes["embedded_name"].Kind() != reflect.String || fieldTypes["string_list"].Kind() != reflect.Slice {
		t.Fatalf("jsonFieldTypes() = %#v, want embedded string and string slice", fieldTypes)
	}
	if _, ok := fieldTypes["_"]; ok {
		t.Fatalf("jsonFieldTypes() contains blank field in %#v", fieldTypes)
	}
}

// TestSplitPackageFilePath_EdgeCases verifies package file-path splitting for
// root files, nested paths, and slash-only values.
func TestSplitPackageFilePath_EdgeCases(t *testing.T) {
	tests := []struct {
		path     string
		wantDir  string
		wantFile string
	}{
		{path: "", wantDir: ".", wantFile: ""},
		{path: "/", wantDir: ".", wantFile: ""},
		{path: "package.tgz", wantDir: ".", wantFile: "package.tgz"},
		{path: "/packages/npm/package.tgz/", wantDir: "packages/npm", wantFile: "package.tgz"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			dir, filename := splitPackageFilePath(tt.path)
			if dir != tt.wantDir || filename != tt.wantFile {
				t.Fatalf("splitPackageFilePath(%q) = %q/%q, want %q/%q", tt.path, dir, filename, tt.wantDir, tt.wantFile)
			}
		})
	}
}

// TestUnmarshalParams_CoercesNumericPathAliasesToStrings verifies numeric IDs
// remain usable after alias normalization rewrites them to path-style fields.
func TestUnmarshalParams_CoercesNumericPathAliasesToStrings(t *testing.T) {
	project, err := UnmarshalParams[testProjectPathInput](map[string]any{"project_id": float64(42)})
	if err != nil {
		t.Fatalf("UnmarshalParams(project_id) error = %v", err)
	}
	if project.ProjectPath != "42" {
		t.Fatalf("ProjectPath = %q, want 42", project.ProjectPath)
	}

	group, err := UnmarshalParams[testGroupPathInput](map[string]any{"group_id": float64(7)})
	if err != nil {
		t.Fatalf("UnmarshalParams(group_id) error = %v", err)
	}
	if group.GroupPath != "7" {
		t.Fatalf("GroupPath = %q, want 7", group.GroupPath)
	}

	full, err := UnmarshalParams[testFullPathInput](map[string]any{"group_id": float64(9)})
	if err != nil {
		t.Fatalf("UnmarshalParams(full_path) error = %v", err)
	}
	if full.FullPath != "9" {
		t.Fatalf("FullPath = %q, want 9", full.FullPath)
	}
}

// TestNormalizeParamAliasesForSchema_NormalizesAndCoerces verifies schema-led
// normalization covers common aliases, active/paused inversion, numeric
// coercion, numeric string IDs, string arrays, and comma-separated label
// fields without needing a Go struct type.
func TestNormalizeParamAliasesForSchema_NormalizesAndCoerces(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"query":                    map[string]any{"type": "string"},
			"merge_request_iid":        map[string]any{"type": "integer"},
			"project_id":               map[string]any{"type": "string"},
			"link_url":                 map[string]any{"type": "string"},
			"labels":                   map[string]any{"type": "string"},
			"source_branch":            map[string]any{"type": "string"},
			"target_branch":            map[string]any{"type": "string"},
			"environment_scope":        map[string]any{"type": "string"},
			"auto_merge":               map[string]any{"type": "boolean"},
			"paused":                   map[string]any{"type": "boolean"},
			"assignee_ids":             map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
			"variables":                map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"weight":                   map[string]any{"type": "number"},
			"path":                     map[string]any{"type": "string"},
			"filename":                 map[string]any{"type": "string"},
			"note":                     map[string]any{"type": "string"},
			"destination_storage_name": map[string]any{"type": "string"},
		},
	}
	params := map[string]any{
		"search":                       "bug",
		"mr_iid":                       "17",
		"project_path":                 float64(42),
		"link":                         "https://example.test",
		"labels":                       []any{"bug", "urgent"},
		"from":                         "feature",
		"to":                           "main",
		"environment":                  "production",
		"merge_when_pipeline_succeeds": true,
		"active":                       false,
		"assignee_ids":                 []any{"10", "11"},
		"variables":                    "DEPLOY_ENV=prod",
		"weight":                       "3.5",
		"file_path":                    "packages/npm/package.tgz",
		"body":                         "review note",
		"shard":                        "default",
	}

	got := NormalizeParamAliasesForSchema(params, schema)
	if got["query"] != "bug" || got["merge_request_iid"] != int64(17) || got["project_id"] != "42" {
		t.Fatalf("basic normalized values = %#v", got)
	}
	if got["link_url"] != "https://example.test" || got["labels"] != "bug,urgent" {
		t.Fatalf("link/labels values = %#v", got)
	}
	if got["source_branch"] != "feature" || got["target_branch"] != "main" {
		t.Fatalf("branch values = %#v", got)
	}
	if got["environment_scope"] != "production" || got["auto_merge"] != true || got["paused"] != true {
		t.Fatalf("environment/auto_merge/paused values = %#v", got)
	}
	if !reflect.DeepEqual(got["assignee_ids"], []any{int64(10), int64(11)}) {
		t.Fatalf("assignee_ids = %#v", got["assignee_ids"])
	}
	if !reflect.DeepEqual(got["variables"], []string{"DEPLOY_ENV=prod"}) {
		t.Fatalf("variables = %#v", got["variables"])
	}
	if got["weight"] != 3.5 {
		t.Fatalf("weight = %#v", got["weight"])
	}
	if got["path"] != "packages/npm" || got["filename"] != "package.tgz" {
		t.Fatalf("file_path split values = %#v", got)
	}
	if got["note"] != "review note" || got["destination_storage_name"] != "default" {
		t.Fatalf("note/storage shard values = %#v", got)
	}
	for _, alias := range []string{"search", "mr_iid", "project_path", "link", "from", "to", "environment", "merge_when_pipeline_succeeds", "active", "file_path", "body", "shard"} {
		t.Run(alias, func(t *testing.T) {
			if _, exists := got[alias]; exists {
				t.Fatalf("alias %q still present in %#v", alias, got)
			}
		})
	}
}

// TestNormalizeParamAliasesForSchemaWithExplanation verifies schema-led alias
// explanations report parameter names without exposing parameter values.
func TestNormalizeParamAliasesForSchemaWithExplanation(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"query":             map[string]any{"type": "string"},
			"merge_request_iid": map[string]any{"type": "integer"},
		},
	}
	params := map[string]any{"search": "private text", "mr_iid": 7}

	normalized, explanations := NormalizeParamAliasesForSchemaWithExplanation(params, schema)
	if normalized["query"] != "private text" || normalized["merge_request_iid"] != 7 {
		t.Fatalf("normalized = %#v, want query and merge_request_iid", normalized)
	}
	if len(explanations) != 2 {
		t.Fatalf("explanations = %+v, want two explanations", explanations)
	}
	for _, explanation := range explanations {
		if explanation.Source != "schema_common" {
			t.Fatalf("explanation = %+v, want schema_common source", explanation)
		}
		if strings.Contains(explanation.Notes, "private") || explanation.Alias == "private text" || explanation.Canonical == "private text" {
			t.Fatalf("explanation = %+v, leaked parameter value", explanation)
		}
	}
}

// TestNormalizeParamAliasesForSchemaWithExplanation_IDAlias verifies NormalizeParamAliasesForSchemaWithExplanation when ID alias.
func TestNormalizeParamAliasesForSchemaWithExplanation_IDAlias(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"name":       map[string]any{"type": "string"},
			"project_id": map[string]any{"type": "string"},
		},
	}
	normalized, explanations := NormalizeParamAliasesForSchemaWithExplanation(map[string]any{"id": "group/project"}, schema)
	if normalized["project_id"] != "group/project" {
		t.Fatalf("normalized = %#v, want project_id alias", normalized)
	}
	if len(explanations) != 1 || explanations[0].Alias != "id" || explanations[0].Canonical != "project_id" {
		t.Fatalf("explanations = %+v, want id -> project_id", explanations)
	}
}

// TestNormalizeParamAliasesForSchemaWithExplanation_IDAliasAmbiguous verifies NormalizeParamAliasesForSchemaWithExplanation when ID alias ambiguous.
func TestNormalizeParamAliasesForSchemaWithExplanation_IDAliasAmbiguous(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"project_id": map[string]any{"type": "string"},
			"group_id":   map[string]any{"type": "string"},
		},
	}
	_, explanations := NormalizeParamAliasesForSchemaWithExplanation(map[string]any{"id": "group/project"}, schema)
	if len(explanations) != 0 {
		t.Fatalf("explanations = %+v, want no ambiguous id alias explanation", explanations)
	}
}

// TestNormalizeParamAliasesForSchemaWithExplanation_EmptyAndRejectedIDAlias verifies NormalizeParamAliasesForSchemaWithExplanation when empty and rejected ID alias.
func TestNormalizeParamAliasesForSchemaWithExplanation_EmptyAndRejectedIDAlias(t *testing.T) {
	if _, explanations := NormalizeParamAliasesForSchemaWithExplanation(nil, map[string]any{"properties": map[string]any{"project_id": map[string]any{"type": "string"}}}); explanations != nil {
		t.Fatalf("explanations = %+v, want nil for empty params", explanations)
	}
	if _, explanations := NormalizeParamAliasesForSchemaWithExplanation(map[string]any{"id": "group/project"}, map[string]any{"properties": map[string]any{"id": map[string]any{"type": "string"}}}); len(explanations) != 0 {
		t.Fatalf("explanations = %+v, want empty when schema accepts id", explanations)
	}
	if _, explanations := NormalizeParamAliasesForSchemaWithExplanation(map[string]any{"id": "group/project"}, map[string]any{"properties": map[string]any{"name": map[string]any{"type": "string"}}}); len(explanations) != 0 {
		t.Fatalf("explanations = %+v, want empty without a canonical _id field", explanations)
	}
}

// TestNormalizeParamAliasesForSchema_CanonicalWins verifies aliases are
// dropped when the canonical parameter is already present and the schema does
// not accept the alias.
func TestNormalizeParamAliasesForSchema_CanonicalWins(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{"query": map[string]any{"type": "string"}}}
	params := map[string]any{"query": "canonical", "search": "alias"}

	got := NormalizeParamAliasesForSchema(params, schema)
	if got["query"] != "canonical" {
		t.Fatalf("query = %#v, want canonical", got["query"])
	}
	if _, exists := got["search"]; exists {
		t.Fatalf("search alias still present: %#v", got)
	}
}

// TestNormalizeParamAliasesForSchema_EachGuardLeavesWhatItShould verifies the
// half of every alias guard the rewriting cases never reach: a canonical the
// caller already sent is kept over the alias, and an alias is left alone when
// the schema takes the alias itself or does not take its canonical. Each case
// is the one input that turns its guard the other way, and the whole result
// is compared, so a guard that rewrote anyway would show as a changed key.
func TestNormalizeParamAliasesForSchema_EachGuardLeavesWhatItShould(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		schema map[string]any
		params map[string]any
		want   map[string]any
	}{
		{
			name:   "id beside its canonical keeps the canonical",
			schema: testActionSpecSchema("project_id"),
			params: map[string]any{"id": "a/b", "project_id": "c/d"},
			want:   map[string]any{"project_id": "c/d"},
		},
		{
			name:   "iid beside its canonical keeps the canonical",
			schema: testActionSpecSchema("issue_iid"),
			params: map[string]any{"iid": "1", "issue_iid": "2"},
			want:   map[string]any{"issue_iid": "2"},
		},
		{
			name:   "environment where the schema takes no name",
			schema: testActionSpecSchema("description"),
			params: map[string]any{"environment": "prod"},
			want:   map[string]any{"environment": "prod"},
		},
		{
			name:   "environment where the schema takes environment too",
			schema: testActionSpecSchema("name", "environment"),
			params: map[string]any{"environment": "prod"},
			want:   map[string]any{"environment": "prod"},
		},
		{
			name:   "environment_id where the schema takes it too",
			schema: testActionSpecSchema("environment", "environment_id"),
			params: map[string]any{"environment_id": "prod"},
			want:   map[string]any{"environment_id": "prod"},
		},
		{
			name:   "environment_id beside environment keeps environment",
			schema: testActionSpecSchema("environment"),
			params: map[string]any{"environment_id": "a", "environment": "b"},
			want:   map[string]any{"environment": "b"},
		},
		{
			name:   "discussion_id where the schema takes no note_id",
			schema: testActionSpecSchema("description"),
			params: map[string]any{"discussion_id": "x", "description": "hi"},
			want:   map[string]any{"discussion_id": "x", "description": "hi"},
		},
		{
			name:   "active where the schema takes active too",
			schema: testActionSpecSchema("paused", "active"),
			params: map[string]any{"active": true},
			want:   map[string]any{"active": true},
		},
		{
			name:   "branches already given keep their aliases untouched",
			schema: testActionSpecSchema("source_branch", "target_branch"),
			params: map[string]any{"source_branch": "a", "ref": "b", "target_branch": "c", "to": "d"},
			want:   map[string]any{"source_branch": "a", "ref": "b", "target_branch": "c", "to": "d"},
		},
		{
			name:   "a branch alias the schema takes is not a branch",
			schema: testActionSpecSchema("source_branch", "target_branch", "ref"),
			params: map[string]any{"ref": "feature"},
			want:   map[string]any{"ref": "feature"},
		},
		{
			name:   "a branch alias that is not text is not a branch",
			schema: testActionSpecSchema("source_branch", "target_branch"),
			params: map[string]any{"ref": float64(7)},
			want:   map[string]any{"ref": float64(7)},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := NormalizeParamAliasesForSchema(testCase.params, testCase.schema); !reflect.DeepEqual(got, testCase.want) {
				t.Errorf("NormalizeParamAliasesForSchema() = %#v, want %#v", got, testCase.want)
			}
		})
	}
}

// TestNormalizeParamAliasesForSchemaWithExplanation_ExplainsOnlyARewrite
// verifies the explanation names an alias only where the normalization would
// rewrite it: never beside its canonical, never where the schema lacks the
// canonical or takes the alias, and never for a schema with no properties.
func TestNormalizeParamAliasesForSchemaWithExplanation_ExplainsOnlyARewrite(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		schema map[string]any
		params map[string]any
	}{
		{name: "canonical already sent", schema: testActionSpecSchema("query"), params: map[string]any{"search": "a", "query": "b"}},
		{name: "schema lacks the canonical", schema: testActionSpecSchema("description"), params: map[string]any{"search": "a"}},
		{name: "schema takes the alias", schema: testActionSpecSchema("query", "search"), params: map[string]any{"search": "a"}},
		{name: "schema has no properties", schema: map[string]any{"type": "object"}, params: map[string]any{"search": "a"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if _, explanations := NormalizeParamAliasesForSchemaWithExplanation(testCase.params, testCase.schema); len(explanations) != 0 {
				t.Errorf("explanations = %+v, want none", explanations)
			}
		})
	}
}

// TestNormalizeParamAliasesForSchema_ObservedDynamicAliases verifies aliases
// seen in dynamic execution traces normalize only when the selected schema
// exposes the canonical field.
func TestNormalizeParamAliasesForSchema_ObservedDynamicAliases(t *testing.T) {
	tests := map[string]struct {
		schema map[string]any
		params map[string]any
		want   map[string]any
	}{
		"id to project_id": {
			schema: map[string]any{"properties": map[string]any{"project_id": map[string]any{"type": "integer"}}},
			params: map[string]any{"id": "42"},
			want:   map[string]any{"project_id": int64(42)},
		},
		"id to group_id": {
			schema: map[string]any{"properties": map[string]any{"group_id": map[string]any{"type": "string"}}},
			params: map[string]any{"id": 99},
			want:   map[string]any{"group_id": "99"},
		},
		"id to user_id": {
			schema: map[string]any{"properties": map[string]any{"user_id": map[string]any{"type": "integer"}}},
			params: map[string]any{"id": "123"},
			want:   map[string]any{"user_id": int64(123)},
		},
		"iid to only iid field": {
			schema: map[string]any{"properties": map[string]any{"epic_iid": map[string]any{"type": "integer"}}},
			params: map[string]any{"iid": "16"},
			want:   map[string]any{"epic_iid": int64(16)},
		},
		"ambiguous id is preserved": {
			schema: map[string]any{"properties": map[string]any{"project_id": map[string]any{"type": "integer"}, "group_id": map[string]any{"type": "integer"}}},
			params: map[string]any{"id": "42"},
			want:   map[string]any{"id": "42"},
		},
		"ambiguous iid is preserved": {
			schema: map[string]any{"properties": map[string]any{"epic_iid": map[string]any{"type": "integer"}, "child_iid": map[string]any{"type": "integer"}}},
			params: map[string]any{"iid": "42"},
			want:   map[string]any{"iid": "42"},
		},
		"branch to branch_name": {
			schema: map[string]any{"properties": map[string]any{"branch_name": map[string]any{"type": "string"}}},
			params: map[string]any{"branch": "main"},
			want:   map[string]any{"branch_name": "main"},
		},
		"branch to ref": {
			schema: map[string]any{"properties": map[string]any{"ref": map[string]any{"type": "string"}}},
			params: map[string]any{"branch": "main"},
			want:   map[string]any{"ref": "main"},
		},
		"feature_flag_name to name": {
			schema: map[string]any{"properties": map[string]any{"name": map[string]any{"type": "string"}}},
			params: map[string]any{"feature_flag_name": "eval-flag"},
			want:   map[string]any{"name": "eval-flag"},
		},
		"emoji_name to name": {
			schema: map[string]any{"properties": map[string]any{"name": map[string]any{"type": "string"}}},
			params: map[string]any{"emoji_name": "eyes"},
			want:   map[string]any{"name": "eyes"},
		},
		"award_emoji to name": {
			schema: map[string]any{"properties": map[string]any{"name": map[string]any{"type": "string"}}},
			params: map[string]any{"award_emoji": "eyes"},
			want:   map[string]any{"name": "eyes"},
		},
		"award to name": {
			schema: map[string]any{"properties": map[string]any{"name": map[string]any{"type": "string"}}},
			params: map[string]any{"award": "thumbsup"},
			want:   map[string]any{"name": "thumbsup"},
		},
		"time_estimate to duration": {
			schema: map[string]any{"properties": map[string]any{"duration": map[string]any{"type": "string"}}},
			params: map[string]any{"time_estimate": "1h"},
			want:   map[string]any{"duration": "1h"},
		},
		"environment to name when schema only names protected environment": {
			schema: map[string]any{"properties": map[string]any{"name": map[string]any{"type": "string"}}},
			params: map[string]any{"environment": "staging"},
			want:   map[string]any{"name": "staging"},
		},
		"environment_id to environment when schema names protected environment": {
			schema: map[string]any{"properties": map[string]any{"environment": map[string]any{"type": "string"}}},
			params: map[string]any{"environment_id": "staging"},
			want:   map[string]any{"environment": "staging"},
		},
		"environment_id is preserved when schema accepts environment_id": {
			schema: map[string]any{"properties": map[string]any{"environment_id": map[string]any{"type": "integer"}}},
			params: map[string]any{"environment_id": "42"},
			want:   map[string]any{"environment_id": int64(42)},
		},
		"url encoded project path is decoded": {
			schema: map[string]any{"properties": map[string]any{"project_id": map[string]any{"type": "string"}}},
			params: map[string]any{"project_id": "my-org%2Ftools%2Fgitlab-mcp-server"},
			want:   map[string]any{"project_id": "my-org/tools/gitlab-mcp-server"},
		},
		"url encoded namespace path is decoded": {
			schema: map[string]any{"properties": map[string]any{"namespace_id": map[string]any{"type": "string"}}},
			params: map[string]any{"namespace_id": "team%2Fapp"},
			want:   map[string]any{"namespace_id": "team/app"},
		},
		"alias is preserved when schema accepts alias": {
			schema: map[string]any{"properties": map[string]any{"name": map[string]any{"type": "string"}, "emoji_name": map[string]any{"type": "string"}}},
			params: map[string]any{"emoji_name": "eyes"},
			want:   map[string]any{"emoji_name": "eyes"},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			got := NormalizeParamAliasesForSchema(tc.params, tc.schema)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("NormalizeParamAliasesForSchema() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

// TestNormalizeParamAliasesForSchema_IgnoresSchemasWithoutProperties verifies
// params are returned unchanged when no schema properties are available.
func TestNormalizeParamAliasesForSchema_IgnoresSchemasWithoutProperties(t *testing.T) {
	params := map[string]any{"search": "bug"}
	got := NormalizeParamAliasesForSchema(params, map[string]any{"type": "object"})
	if !reflect.DeepEqual(got, params) {
		t.Fatalf("got %#v, want unchanged %#v", got, params)
	}
}

// TestRequiredMissingAndUnknownParamNames_SchemaValidation_ReturnsSortedMissingAndUnknown verifies required parameter sorting,
// missing required detection, and unknown parameter detection from JSON Schema
// properties.
func TestRequiredMissingAndUnknownParamNames_SchemaValidation_ReturnsSortedMissingAndUnknown(t *testing.T) {
	schema := map[string]any{
		"required": []any{"project_id", "name", ""},
		"properties": map[string]any{
			"project_id": map[string]any{"type": "string"},
			"name":       map[string]any{"type": "string"},
		},
	}
	if got := requiredParamNames(schema); !reflect.DeepEqual(got, []string{"name", "project_id"}) {
		t.Fatalf("requiredParamNames() = %#v", got)
	}
	if got := missingRequiredParamNames(schema, map[string]any{"project_id": "group/project"}); !reflect.DeepEqual(got, []string{"name"}) {
		t.Fatalf("missingRequiredParamNames() = %#v", got)
	}
	if !hasUnknownParamNames(schema, map[string]any{"unknown": true}) {
		t.Fatal("hasUnknownParamNames() = false, want true")
	}
	if hasUnknownParamNames(schema, map[string]any{"name": "value"}) {
		t.Fatal("known params reported as unknown")
	}
}

// TestUnmarshalParams_RejectsUnknownField verifies that params containing a
// key that is not declared on the target type produce an actionable error
// (mirroring the JSON Schema additionalProperties:false lockdown applied to
// tools/list responses) so an LLM that mistypes a parameter name receives a
// clear "unknown field" diagnostic instead of having the value silently
// dropped.
func TestUnmarshalParams_RejectsUnknownField(t *testing.T) {
	params := map[string]any{
		"name":           "proj",
		"id":             float64(42),
		"unknown_field!": "should-fail",
	}
	_, err := UnmarshalParams[testInput](params)
	if err == nil {
		t.Fatal("expected error for unknown field, got nil")
	}
	if !strings.Contains(err.Error(), "unknown field") {
		t.Errorf("expected error to mention 'unknown field', got: %v", err)
	}
}

// hintingInput is an input that explains one field it does not have.
type hintingInput struct {
	Name string `json:"name"`
}

// UnknownFieldHint implements [UnknownFieldHinter].
func (hintingInput) UnknownFieldHint(field string) string {
	if field != "title" {
		return ""
	}
	return "Give the title as name"
}

// TestUnmarshalParams_UnknownField_IsExplainedByTheInputThatKnowsIt verifies
// that an input that knows what a field it does not have is for says so beside
// the refusal, and that any other field and any other failure keep the message
// they had.
func TestUnmarshalParams_UnknownField_IsExplainedByTheInputThatKnowsIt(t *testing.T) {
	for _, tc := range []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"a field it knows", map[string]any{"title": "x"}, `unknown field "title". Give the title as name`},
		{"a field it does not know", map[string]any{"label": "x"}, `unknown field "label"`},
		{"a value of the wrong type", map[string]any{"name": map[string]any{}}, "cannot unmarshal object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := UnmarshalParams[hintingInput](tc.params)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to say %q", err, tc.want)
			}
			if tc.name != "a field it knows" && strings.Contains(err.Error(), "Give the title") {
				t.Errorf("error = %v, want no hint", err)
			}
		})
	}
}

// TestUnknownFieldRefusal_AnswersOnlyAFieldTheInputExplains verifies the
// refusal a surface gives before the SDK validates the call: it is the meta
// dispatcher's own for a field the input explains, below an unread one too,
// and there is none for params that decode, a field nobody explains, a value of
// the wrong type, params that do not encode, and a route whose input explains
// nothing or is not known.
func TestUnknownFieldRefusal_AnswersOnlyAFieldTheInputExplains(t *testing.T) {
	hinting := RouteAction(nil, func(context.Context, *gitlabclient.Client, hintingInput) (testOutput, error) {
		return testOutput{}, nil
	})
	plain := RouteAction(nil, func(context.Context, *gitlabclient.Client, testInput) (testOutput, error) { return testOutput{}, nil })
	for _, tc := range []struct {
		name   string
		route  ActionRoute
		params map[string]any
		want   string
	}{
		{"a field the input explains", hinting, map[string]any{"title": "x"}, `demo: invalid params for this action: json: unknown field "title". Give the title as name`},
		{"params that decode", hinting, map[string]any{"name": "x"}, ""},
		{"a field nobody explains", hinting, map[string]any{"label": "x"}, ""},
		{"a value of the wrong type", hinting, map[string]any{"name": map[string]any{}}, ""},
		{"params that do not encode", hinting, map[string]any{"title": make(chan int)}, ""},
		{"an input that explains nothing", plain, map[string]any{"title": "x"}, ""},
		{"no input type", ActionRoute{}, map[string]any{"title": "x"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := refusalText(UnknownFieldRefusal("demo", tc.route, tc.params)); got != tc.want {
				t.Errorf("UnknownFieldRefusal() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestCoerceNumericStrings verifies the coercion helper directly.
func TestCoerceNumericStrings(t *testing.T) {
	params := map[string]any{
		"int_val":    "42",
		"float_val":  "3.14",
		"str_val":    "hello",
		"number_val": float64(99),
		"bool_val":   true,
	}
	got := coerceNumericStrings(params)

	if v, ok := got["int_val"].(int64); !ok || v != 42 {
		t.Errorf("int_val = %v (%T), want int64(42)", got["int_val"], got["int_val"])
	}
	if v, ok := got["float_val"].(float64); !ok || v != 3.14 {
		t.Errorf("float_val = %v (%T), want float64(3.14)", got["float_val"], got["float_val"])
	}
	if v, ok := got["str_val"].(string); !ok || v != "hello" {
		t.Errorf("str_val = %v (%T), want string(hello)", got["str_val"], got["str_val"])
	}
	if v, ok := got["number_val"].(float64); !ok || v != 99 {
		t.Errorf("number_val = %v (%T), want float64(99)", got["number_val"], got["number_val"])
	}
	if v, ok := got["bool_val"].(bool); !ok || !v {
		t.Errorf("bool_val = %v (%T), want bool(true)", got["bool_val"], got["bool_val"])
	}
}

// TestCoercionHelpers_CoverNumericAndSchemaBranches verifies lower-level
// coercion helpers across integer, unsigned, float, slice, and schema paths.
func TestCoercionHelpers_CoverNumericAndSchemaBranches(t *testing.T) {
	assertNumericIDStringBranches(t)
	assertNumericValueCoercionBranches(t)
	assertSliceValueCoercionBranches(t)
	assertSchemaCoercionBranches(t)
	assertStringListAndJSONHelpers(t)
}

func assertNumericIDStringBranches(t *testing.T) {
	t.Helper()
	numericValues := []any{int(1), int8(2), int16(3), int32(4), int64(5), uint(6), uint8(7), uint16(8), uint32(9), uint64(10), json.Number("11"), float32(12), float64(13)}
	for _, value := range numericValues {
		if text, ok := numericIDString(value); !ok || text == "" {
			t.Fatalf("numericIDString(%T %[1]v) = %q/%v, want numeric string", value, text, ok)
		}
	}
	for _, value := range []any{json.Number("1.5"), float64(1.2), "12"} {
		if text, ok := numericIDString(value); ok || text != "" {
			t.Fatalf("numericIDString(%T %[1]v) = %q/%v, want empty false", value, text, ok)
		}
	}
	if text, ok := integerFloatString(1.5); ok || text != "" {
		t.Fatalf("integerFloatString(1.5) = %q/%v, want empty false", text, ok)
	}
}

func assertNumericValueCoercionBranches(t *testing.T) {
	t.Helper()
	unsigned, changed, err := coerceUnsignedIntegerValue("count", "7")
	if err != nil || !changed || unsigned != uint64(7) {
		t.Fatalf("coerceUnsignedIntegerValue() = %#v/%v/%v", unsigned, changed, err)
	}
	for _, value := range []string{"-1", "bad"} {
		if _, _, unsignedErr := coerceUnsignedIntegerValue("count", value); unsignedErr == nil {
			t.Fatalf("coerceUnsignedIntegerValue(%q) error = nil, want error", value)
		}
	}
	floatValue, changed, err := coerceFloatValue("weight", "3.5")
	if err != nil || !changed || floatValue != 3.5 {
		t.Fatalf("coerceFloatValue() = %#v/%v/%v", floatValue, changed, err)
	}
	if _, _, floatErr := coerceFloatValue("weight", "bad"); floatErr == nil {
		t.Fatal("coerceFloatValue(bad) error = nil, want error")
	}

	if value, valueChanged, valueErr := coerceValueForTargetType("count", "8", reflect.TypeFor[uint]()); valueErr != nil || !valueChanged || value != uint64(8) {
		t.Fatalf("coerceValueForTargetType(uint) = %#v/%v/%v", value, valueChanged, valueErr)
	}
	if value, valueChanged, valueErr := coerceValueForTargetType("weight", "4.25", reflect.TypeFor[*float64]()); valueErr != nil || !valueChanged || value != 4.25 {
		t.Fatalf("coerceValueForTargetType(*float64) = %#v/%v/%v", value, valueChanged, valueErr)
	}
	if value, valueChanged, valueErr := coerceValueForTargetType("name", "project", reflect.TypeFor[string]()); valueErr != nil || valueChanged || value != "project" {
		t.Fatalf("coerceValueForTargetType(string) = %#v/%v/%v", value, valueChanged, valueErr)
	}
}

func assertSliceValueCoercionBranches(t *testing.T) {
	t.Helper()
	sliceValue, changed, err := coerceSliceValueForTargetType("ids", []string{"1", "2"}, reflect.TypeFor[int64]())
	if err != nil || !changed || !reflect.DeepEqual(sliceValue, []any{int64(1), int64(2)}) {
		t.Fatalf("coerceSliceValueForTargetType() = %#v/%v/%v", sliceValue, changed, err)
	}
	if _, _, sliceErr := coerceSliceValueForTargetType("ids", []any{"bad"}, reflect.TypeFor[int64]()); sliceErr == nil {
		t.Fatal("coerceSliceValueForTargetType(bad) error = nil, want error")
	}
	if value, sliceChanged, sliceErr := coerceSliceValueForTargetType("names", []string{"a"}, reflect.TypeFor[string]()); sliceErr != nil || sliceChanged || !reflect.DeepEqual(value, []string{"a"}) {
		t.Fatalf("coerceSliceValueForTargetType(non-numeric) = %#v/%v/%v", value, sliceChanged, sliceErr)
	}
	if value, valueChanged, valueErr := coerceValueForTargetType("ids", []any{int64(1)}, reflect.TypeFor[[]int64]()); valueErr != nil || valueChanged || !reflect.DeepEqual(value, []any{int64(1)}) {
		t.Fatalf("coerceValueForTargetType([]int64 unchanged) = %#v/%v/%v", value, valueChanged, valueErr)
	}
	if items, ok := sliceItems(42); ok || items != nil {
		t.Fatalf("sliceItems(non-slice) = %#v/%v, want nil false", items, ok)
	}
}

func assertSchemaCoercionBranches(t *testing.T) {
	t.Helper()
	integerArraySchema := map[string]any{"type": "array", "items": map[string]any{"type": "integer"}}
	arrayValue, changed := coerceSchemaArrayValue([]string{"1", "2"}, integerArraySchema)
	if !changed || !reflect.DeepEqual(arrayValue, []any{int64(1), int64(2)}) {
		t.Fatalf("coerceSchemaArrayValue() = %#v/%v", arrayValue, changed)
	}
	for _, property := range []any{"not-map", map[string]any{}, map[string]any{"items": map[string]any{"type": "string"}}} {
		if value, arrayChanged := coerceSchemaArrayValue([]string{"1"}, property); arrayChanged || !reflect.DeepEqual(value, []string{"1"}) {
			t.Fatalf("coerceSchemaArrayValue(%#v) = %#v/%v, want unchanged", property, value, arrayChanged)
		}
	}
	if !schemaPropertyHasType(map[string]any{"type": []string{"integer", "string"}}, "string") {
		t.Fatal("schemaPropertyHasType([]string) = false, want true")
	}
	if !schemaPropertyHasType(map[string]any{"type": []any{"integer", "string"}}, "integer") {
		t.Fatal("schemaPropertyHasType([]any) = false, want true")
	}
	if schemaPropertyHasType("not-map", "string") {
		t.Fatal("schemaPropertyHasType(non-map) = true, want false")
	}
	if schemaPropertyIsStringArray("not-map") || schemaPropertyIsStringArray(map[string]any{"type": "array"}) {
		t.Fatal("schemaPropertyIsStringArray() accepted invalid schema")
	}
	if schemaPropertyIsString("not-map") {
		t.Fatal("schemaPropertyIsString(non-map) = true, want false")
	}
}

func assertStringListAndJSONHelpers(t *testing.T) {
	t.Helper()
	if value, integerErr := integerFromString("3.0"); integerErr != nil || value != 3 {
		t.Fatalf("integerFromString(3.0) = %d/%v, want 3", value, integerErr)
	}
	if _, emptyErr := integerFromString(""); emptyErr == nil {
		t.Fatal("integerFromString(empty) error = nil, want error")
	}
	for _, value := range []any{[]any{"a", 2}, 42} {
		if csv, ok := stringListToCSV(value); ok || csv != "" {
			t.Fatalf("stringListToCSV(%#v) = %q/%v, want empty false", value, csv, ok)
		}
	}
	params := map[string]any{"labels": "bug"}
	if got := coerceSingleStringArraysForSchema(params, map[string]any{}); !reflect.DeepEqual(got, params) {
		t.Fatalf("coerceSingleStringArraysForSchema(no props) = %#v", got)
	}
	if got := coerceStringListParamsForSchema(params, map[string]any{}); !reflect.DeepEqual(got, params) {
		t.Fatalf("coerceStringListParamsForSchema(no props) = %#v", got)
	}
	if jsonFieldTypes(nil) != nil || jsonFieldTypes(reflect.TypeFor[int]()) != nil {
		t.Fatal("jsonFieldTypes(non-struct) returned non-nil")
	}
}

// WrapAction / WrapVoidAction tests.

// TestWrapAction verifies that WrapAction produces an ActionFunc that
// deserializes params, calls the typed handler, and returns its result.
func TestWrapAction(t *testing.T) {
	fn := func(_ context.Context, _ *gitlabclient.Client, in testInput) (testOutput, error) {
		return testOutput{Result: "hello " + in.Name}, nil
	}
	action := WrapAction(nil, fn)
	got, err := action(context.Background(), map[string]any{"name": "world"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, ok := got.(testOutput)
	if !ok {
		t.Fatalf("result type = %T, want testOutput", got)
	}
	if out.Result != "hello world" {
		t.Errorf("Result = %q, want %q", out.Result, "hello world")
	}
}

// TestWrapAction_ClientBoundToTheRequestWinsOverTheCapturedOne verifies the
// seam that lets one MCP server serve many credentials.
//
// Since one server is built per configuration shape rather than per credential,
// the catalog behind it is bound to the credential-less client that refuses
// every request, and the caller's own arrives on the request context. Every
// catalog action on every surface reaches its handler through one of these four
// wrappers, so this is the single point at which that resolution either happens
// or does not, for the whole tool surface.
//
// The fallback half matters just as much: on stdio and in every test that
// builds a catalog for one real client, nothing binds anything and the captured
// client has to be what the handler receives.
func TestWrapAction_ClientBoundToTheRequestWinsOverTheCapturedOne(t *testing.T) {
	captured := gitlabclient.NewUnboundClient("https://gitlab.example.com")
	bound := gitlabclient.NewUnboundClient("https://gitlab.com")

	cases := []struct {
		name string
		run  func(ctx context.Context, seen *[]*gitlabclient.Client) error
	}{
		{
			name: "WrapAction",
			run: func(ctx context.Context, seen *[]*gitlabclient.Client) error {
				action := WrapAction(captured, func(_ context.Context, c *gitlabclient.Client, _ testInput) (testOutput, error) {
					*seen = append(*seen, c)
					return testOutput{}, nil
				})
				_, err := action(ctx, map[string]any{"name": "x"})
				return err
			},
		},
		{
			name: "WrapVoidAction",
			run: func(ctx context.Context, seen *[]*gitlabclient.Client) error {
				action := WrapVoidAction(captured, func(_ context.Context, c *gitlabclient.Client, _ testInput) error {
					*seen = append(*seen, c)
					return nil
				})
				_, err := action(ctx, map[string]any{"name": "x"})
				return err
			},
		},
		{
			name: "WrapActionWithRequest",
			run: func(ctx context.Context, seen *[]*gitlabclient.Client) error {
				action := WrapActionWithRequest(captured, func(_ context.Context, _ *mcp.CallToolRequest, c *gitlabclient.Client, _ testInput) (testOutput, error) {
					*seen = append(*seen, c)
					return testOutput{}, nil
				})
				_, err := action(ctx, map[string]any{"name": "x"})
				return err
			},
		},
		{
			name: "WrapVoidActionWithRequest",
			run: func(ctx context.Context, seen *[]*gitlabclient.Client) error {
				action := WrapVoidActionWithRequest(captured, func(_ context.Context, _ *mcp.CallToolRequest, c *gitlabclient.Client, _ testInput) error {
					*seen = append(*seen, c)
					return nil
				})
				_, err := action(ctx, map[string]any{"name": "x"})
				return err
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var seen []*gitlabclient.Client
			if err := tc.run(gitlabclient.WithClient(context.Background(), bound), &seen); err != nil {
				t.Fatalf("bound call: %v", err)
			}
			if err := tc.run(context.Background(), &seen); err != nil {
				t.Fatalf("unbound call: %v", err)
			}
			if len(seen) != 2 {
				t.Fatalf("the handler ran %d times, want 2", len(seen))
			}
			if seen[0] != bound {
				t.Errorf("the bound call reached the handler with %p, want the context's client %p", seen[0], bound)
			}
			if seen[1] != captured {
				t.Errorf("the unbound call reached the handler with %p, want the captured client %p", seen[1], captured)
			}
		})
	}
}

// TestWrapAction_UnmarshalError verifies WrapAction returns an error when
// params cannot be deserialized into the input struct.
func TestWrapAction_UnmarshalError(t *testing.T) {
	fn := func(_ context.Context, _ *gitlabclient.Client, in testInput) (testOutput, error) {
		return testOutput{}, nil
	}
	action := WrapAction(nil, fn)
	_, err := action(context.Background(), map[string]any{"id": "bad"})
	if err == nil {
		t.Fatal("expected error for bad params, got nil")
	}
}

// TestWrapVoidAction verifies that WrapVoidAction wraps a void handler
// and returns nil result on success.
func TestWrapVoidAction(t *testing.T) {
	called := false
	fn := func(_ context.Context, _ *gitlabclient.Client, in testInput) error {
		called = true
		return nil
	}
	action := WrapVoidAction(nil, fn)
	got, err := action(context.Background(), map[string]any{"name": "x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != nil {
		t.Errorf("expected nil result, got %v", got)
	}
	if !called {
		t.Error("handler was not called")
	}
}

// TestWrapVoidAction_UnmarshalError verifies WrapVoidAction returns an error
// when params cannot be deserialized.
func TestWrapVoidAction_UnmarshalError(t *testing.T) {
	fn := func(_ context.Context, _ *gitlabclient.Client, in testInput) error {
		return nil
	}
	action := WrapVoidAction(nil, fn)
	_, err := action(context.Background(), map[string]any{"id": "bad"})
	if err == nil {
		t.Fatal("expected error for bad params, got nil")
	}
}

// TestWrapActionWithRequest verifies that WrapActionWithRequest extracts the
// MCP request from context and passes it to the handler.
func TestWrapActionWithRequest(t *testing.T) {
	var gotReq *mcp.CallToolRequest
	fn := func(_ context.Context, req *mcp.CallToolRequest, _ *gitlabclient.Client, in testInput) (testOutput, error) {
		gotReq = req
		return testOutput{Result: "hello " + in.Name}, nil
	}
	action := WrapActionWithRequest(nil, fn)

	fakeReq := &mcp.CallToolRequest{}
	ctx := ContextWithRequest(context.Background(), fakeReq)
	got, err := action(ctx, map[string]any{"name": "world"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotReq != fakeReq {
		t.Error("expected handler to receive the request from context")
	}
	out, ok := got.(testOutput)
	if !ok {
		t.Fatalf("result type = %T, want testOutput", got)
	}
	if out.Result != "hello world" {
		t.Errorf("Result = %q, want %q", out.Result, "hello world")
	}
}

// TestWrapActionWithRequest_NilContext verifies that WrapActionWithRequest
// passes nil when no request is stored in context.
func TestWrapActionWithRequest_NilContext(t *testing.T) {
	var gotReq *mcp.CallToolRequest
	fn := func(_ context.Context, req *mcp.CallToolRequest, _ *gitlabclient.Client, in testInput) (testOutput, error) {
		gotReq = req
		return testOutput{Result: "ok"}, nil
	}
	action := WrapActionWithRequest(nil, fn)
	_, err := action(context.Background(), map[string]any{"name": "x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotReq != nil {
		t.Error("expected nil request when context has no request")
	}
}

// TestRequestFromContext_Absent verifies that RequestFromContext returns nil
// when no request is stored in the context.
func TestRequestFromContext_Absent(t *testing.T) {
	if RequestFromContext(context.Background()) != nil {
		t.Error("expected nil from empty context")
	}
}

// MakeMetaHandler.

// TestMakeMetaHandler_ValidAction verifies MakeMetaHandler dispatches to
// the correct action handler and returns a formatted result.
func TestMakeMetaHandler_ValidAction(t *testing.T) {
	routes := ActionMap{
		"greet": Route(func(_ context.Context, params map[string]any) (any, error) {
			return map[string]string{"msg": "hi"}, nil
		}),
	}
	handler := MakeMetaHandler("test_tool", routes, nil)
	req := &mcp.CallToolRequest{}
	input := MetaToolInput{Action: "greet", Params: map[string]any{}}
	result, raw, err := handler(context.Background(), req, input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("result is nil")
	}
	m, ok := raw.(map[string]string)
	if !ok || m["msg"] != "hi" {
		t.Errorf("raw = %v, want map[msg:hi]", raw)
	}
}

// TestMakeMetaHandler_EmptyAction verifies MakeMetaHandler returns an error
// when the action field is empty.
func TestMakeMetaHandler_EmptyAction(t *testing.T) {
	routes := ActionMap{
		"list": Route(func(_ context.Context, _ map[string]any) (any, error) {
			return struct{}{}, nil
		}),
	}
	handler := MakeMetaHandler("test_tool", routes, nil)
	result, raw, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{})
	if err != nil {
		t.Fatalf("unexpected protocol error: %v", err)
	}
	if raw != nil {
		t.Fatalf("raw result = %#v, want nil", raw)
	}
	if got := metaErrorText(t, result); got != "test_tool: 'action' is required. Valid actions: list" {
		t.Fatalf("error text = %q", got)
	}
}

// TestMakeMetaHandler_UnknownAction verifies MakeMetaHandler returns an error
// for an unrecognized action name.
func TestMakeMetaHandler_UnknownAction(t *testing.T) {
	routes := ActionMap{
		"list": Route(func(_ context.Context, _ map[string]any) (any, error) {
			return struct{}{}, nil
		}),
	}
	handler := MakeMetaHandler("test_tool", routes, nil)
	result, raw, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "bogus"})
	if err != nil {
		t.Fatalf("unexpected protocol error: %v", err)
	}
	if raw != nil {
		t.Fatalf("raw result = %#v, want nil", raw)
	}
	if got := metaErrorText(t, result); got != `test_tool: unknown action "bogus". Valid actions: list` {
		t.Fatalf("error text = %q", got)
	}
}

// TestMakeMetaHandler_ActionAlias verifies that a dotted historical spelling
// reaches the action whose route declares it.
//
// The route is keyed milestone_list, the way a catalog group keys one, and
// carries milestone.list as a compatibility alias; the handler is called with
// the alias and must return the typed output. This protects the compatibility
// layer for user-facing action names.
func TestMakeMetaHandler_ActionAlias(t *testing.T) {
	milestoneList := Route(func(_ context.Context, _ map[string]any) (any, error) {
		return testOutput{Result: "ok"}, nil
	})
	milestoneList.CompatibilityAliases = []string{"milestone.list"}
	routes := ActionMap{"milestone_list": milestoneList}
	handler := MakeMetaHandler("gitlab_project", routes, nil)

	_, raw, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "milestone.list"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, ok := raw.(testOutput)
	if !ok || out.Result != "ok" {
		t.Fatalf("raw = %#v, want test output", raw)
	}
}

// TestMakeMetaHandler_RoutedActionIsNeverRewrittenByAnAlias verifies that an
// action the tool routes runs its own handler even when another action of the
// same tool declares that name as one of its historical spellings.
//
// "current" declares "me" as an alias. With both routed, a call naming "me"
// must run the "me" route; with only "current" routed, the alias still
// resolves. The first half is the shape that sent gitlab_group/group_board_list
// to the epic boards on a licensed instance, where both actions exist.
func TestMakeMetaHandler_RoutedActionIsNeverRewrittenByAnAlias(t *testing.T) {
	route := func(result string, aliases ...string) ActionRoute {
		built := Route(func(_ context.Context, _ map[string]any) (any, error) {
			return testOutput{Result: result}, nil
		})
		built.CompatibilityAliases = aliases
		return built
	}
	tests := map[string]struct {
		routes ActionMap
		want   string
	}{
		"both routed, the named one runs": {routes: ActionMap{"me": route("me"), "current": route("current", "me")}, want: "me"},
		"only the canonical routed":       {routes: ActionMap{"current": route("current", "me")}, want: "current"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			handler := MakeMetaHandler("gitlab_user", tc.routes, nil)
			_, raw, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "me"})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			out, ok := raw.(testOutput)
			if !ok || out.Result != tc.want {
				t.Fatalf("raw = %#v, want the %q route", raw, tc.want)
			}
		})
	}
}

// TestMakeMetaHandler_EnvironmentGetByNameUsesProtectedGet verifies that a
// named protected environment fetch is not routed to the numeric environment
// get action when models send the generic get action.
func TestMakeMetaHandler_EnvironmentGetByNameUsesProtectedGet(t *testing.T) {
	routes := ActionMap{
		"get": Route(func(_ context.Context, _ map[string]any) (any, error) {
			return testOutput{Result: "environment-get"}, nil
		}),
		"protected_get": Route(func(_ context.Context, _ map[string]any) (any, error) {
			return testOutput{Result: "protected-get"}, nil
		}),
	}
	handler := MakeMetaHandler("gitlab_environment", routes, nil)

	_, raw, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "get", Params: map[string]any{"environment_id": "staging"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, ok := raw.(testOutput)
	if !ok || out.Result != "protected-get" {
		t.Fatalf("raw = %#v, want protected-get output", raw)
	}

	_, raw, err = handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "get", Params: map[string]any{"environment_id": "42"}})
	if err != nil {
		t.Fatalf("unexpected numeric get error: %v", err)
	}
	out, ok = raw.(testOutput)
	if !ok || out.Result != "environment-get" {
		t.Fatalf("numeric raw = %#v, want environment-get output", raw)
	}
}

// TestNormalizeActionAlias_ResolvesAgainstTheGroupsOwnRoutes states every
// decision the resolver makes, against a route map shaped the way the catalog
// really builds one: keyed by bare action names, with each route carrying the
// historical spellings its compatibility policy declares.
//
// The map shape is the point. The table this replaced fabricated routes keyed
// by dotted canonical IDs, which no catalog group produces, so it asserted a
// rewrite the server could never perform and the ninety unreachable entries of
// the old alias table read as covered.
func TestNormalizeActionAlias_ResolvesAgainstTheGroupsOwnRoutes(t *testing.T) {
	routes := ActionMap{
		"milestone_get": {CompatibilityAliases: []string{"milestone.get"}},
		"note_create":   {CompatibilityAliases: []string{"issue.note.create", "issue_note.create"}},
		// board_list is an action of its own AND the alias of another, which
		// is the shape that mis-routed group_board_list on a licensed
		// instance.
		"board_list":      {},
		"epic_board_list": {CompatibilityAliases: []string{"board_list"}},
		// Two actions claiming one spelling is a group the catalog refuses,
		// and the resolver must still answer the same way every time.
		"left":  {CompatibilityAliases: []string{"contested"}},
		"right": {CompatibilityAliases: []string{"contested"}},
	}

	testCases := []struct {
		name   string
		action string
		want   string
	}{
		{name: "an alias resolves to the action that claims it", action: "milestone.get", want: "milestone_get"},
		{name: "a second alias of one action resolves too", action: "issue_note.create", want: "note_create"},
		{name: "an alias is matched without case or padding", action: "  Issue.Note.Create  ", want: "note_create"},
		{name: "a routed name is never rewritten", action: "board_list", want: "board_list"},
		{name: "a name the group does not know is unchanged", action: "milestone.list", want: "milestone.list"},
		{name: "an alias two actions claim is unchanged", action: "contested", want: "contested"},
		{name: "an empty action is unchanged", action: "", want: ""},
		{name: "a blank action is unchanged", action: "   ", want: "   "},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := NormalizeActionAlias(testCase.action, routes); got != testCase.want {
				t.Fatalf("NormalizeActionAlias(%q) = %q, want %q", testCase.action, got, testCase.want)
			}
		})
	}

	if got := NormalizeActionAlias("milestone.get", ActionMap{}); got != "milestone.get" {
		t.Fatalf("NormalizeActionAlias against a group with no routes = %q, want unchanged", got)
	}
}

// TestParamValidationError_Unwrap verifies ParamValidationError when unwrap.
func TestParamValidationError_Unwrap(t *testing.T) {
	if got := (*ParamValidationError)(nil).Unwrap(); got != nil {
		t.Fatalf("nil ParamValidationError unwrap = %v, want nil", got)
	}
	baseErr := errors.New("decode failed")
	validationErr := &ParamValidationError{Err: baseErr}
	if !errors.Is(validationErr, baseErr) {
		t.Fatalf("errors.Is(%v, %v) = false, want true", validationErr, baseErr)
	}
	if got := (&ParamValidationError{}).Error(); got != "invalid params" {
		t.Fatalf("empty ParamValidationError error = %q, want invalid params", got)
	}
	if got := (*ParamValidationError)(nil).Error(); got != "invalid params" {
		t.Fatalf("nil ParamValidationError error = %q, want invalid params", got)
	}
	if got := validationErr.Error(); got != "decode failed" {
		t.Fatalf("ParamValidationError error = %q, want the wrapped message", got)
	}
}

// TestMakeMetaHandler_ParamValidationErrorIsToolError verifies that parameter
// type errors are returned as MCP tool errors instead of protocol errors.
//
// The test sends an invalid string for an integer field and asserts that the
// handler returns an IsError result containing the action-specific validation
// message while leaving the raw output nil.
func TestMakeMetaHandler_ParamValidationErrorIsToolError(t *testing.T) {
	routes := ActionMap{
		"create": RouteAction[testInput, testOutput](nil, func(context.Context, *gitlabclient.Client, testInput) (testOutput, error) {
			return testOutput{}, nil
		}),
	}
	handler := MakeMetaHandler("test_tool", routes, nil)

	result, raw, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{
		Action: "create",
		Params: map[string]any{"id": "not-an-int"},
	})
	if err != nil {
		t.Fatalf("unexpected protocol error: %v", err)
	}
	if raw != nil {
		t.Fatalf("raw result = %#v, want nil", raw)
	}
	if got := metaErrorText(t, result); !strings.Contains(got, `test_tool/create: invalid params for this action`) {
		t.Fatalf("error text = %q, want validation tool error", got)
	}

	// The dynamic surface runs its actions through this handler and serves no
	// meta-tool, so its own name for the call is the one a refusal carries.
	result, _, err = handler(WithCallName(t.Context(), "execute/test.create"), &mcp.CallToolRequest{}, MetaToolInput{
		Action: "create",
		Params: map[string]any{"id": "not-an-int"},
	})
	if err != nil {
		t.Fatalf("unexpected protocol error: %v", err)
	}
	if got := metaErrorText(t, result); !strings.Contains(got, "execute/test.create: invalid params for this action") || strings.Contains(got, "test_tool") {
		t.Fatalf("error text = %q, want it under the name the caller called", got)
	}
}

// TestMakeMetaHandler_MissingRequiredParamsIsToolError verifies that missing
// required nested params are reported as MCP tool errors.
//
// The test registers a route with a required name field, omits params entirely,
// and asserts the returned tool-error text points at both params and name.
func TestMakeMetaHandler_MissingRequiredParamsIsToolError(t *testing.T) {
	routes := ActionMap{
		"create": RouteAction[testRequiredInput, testOutput](nil, func(context.Context, *gitlabclient.Client, testRequiredInput) (testOutput, error) {
			return testOutput{}, nil
		}),
	}
	handler := MakeMetaHandler("test_tool", routes, nil)

	result, raw, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "create"})
	if err != nil {
		t.Fatalf("unexpected protocol error: %v", err)
	}
	if raw != nil {
		t.Fatalf("raw result = %#v, want nil", raw)
	}
	got := metaErrorText(t, result)
	if !strings.Contains(got, "params' is required") || !strings.Contains(got, "name") {
		t.Fatalf("error text = %q, want required params", got)
	}
}

// metaErrorText supports meta error text assertions in toolutil tests.
func metaErrorText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if result == nil || !result.IsError {
		t.Fatalf("result = %#v, want IsError result", result)
	}
	if len(result.Content) == 0 {
		t.Fatal("error result content is empty")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] = %T, want TextContent", result.Content[0])
	}
	return text.Text
}

// TestMakeMetaHandler_CustomFormatter verifies MakeMetaHandler uses a custom
// FormatResultFunc when provided.
func TestMakeMetaHandler_CustomFormatter(t *testing.T) {
	routes := ActionMap{
		"ping": Route(func(_ context.Context, _ map[string]any) (any, error) {
			return "pong", nil
		}),
	}
	customFmt := func(raw any) *mcp.CallToolResult {
		return SuccessResult("CUSTOM:" + raw.(string))
	}
	handler := MakeMetaHandler("test_tool", routes, customFmt)
	result, _, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "ping"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	tc, ok := result.Content[0].(*mcp.TextContent)
	if !ok || tc.Text != "CUSTOM:pong" {
		t.Errorf("result text = %q, want %q", tc.Text, "CUSTOM:pong")
	}
}

// TestMakeMetaHandler_NilFormatterResult_UsesDefaultFormatter verifies that a
// nil custom formatter result falls back to the default formatter.
func TestMakeMetaHandler_NilFormatterResult_UsesDefaultFormatter(t *testing.T) {
	routes := ActionMap{
		"stats": Route(func(_ context.Context, _ map[string]any) (any, error) {
			return map[string]int{"count": 5}, nil
		}),
	}
	formatter := func(any) *mcp.CallToolResult {
		return nil
	}
	handler := MakeMetaHandler("test_tool", routes, formatter)

	result, raw, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "stats"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("result = %#v, want successful fallback result", result)
	}
	if len(result.Content) == 0 {
		t.Fatal("fallback result content is empty")
	}
	m, ok := raw.(map[string]int)
	if !ok || m["count"] != 5 {
		t.Fatalf("structured content = %#v, want count 5", raw)
	}
}

// TestMakeMetaHandler_IsErrorResult_OmitsStructuredContent verifies that error
// formatter results do not expose structured content.
func TestMakeMetaHandler_IsErrorResult_OmitsStructuredContent(t *testing.T) {
	routes := ActionMap{
		"blocked": Route(func(_ context.Context, _ map[string]any) (any, error) {
			return map[string]string{"status": "blocked"}, nil
		}),
	}
	formatter := func(any) *mcp.CallToolResult {
		return ErrorResult("blocked")
	}
	handler := MakeMetaHandler("test_tool", routes, formatter)

	result, raw, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "blocked"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("result = %#v, want IsError result", result)
	}
	if raw != nil {
		t.Fatalf("structured content = %#v, want nil for IsError result", raw)
	}
}

// defaultFormatResult.

// TestDefaultFormatResult_NilResult verifies "ok" text for nil result.
func TestDefaultFormatResult_Nil(t *testing.T) {
	got := defaultFormatResult(nil)
	tc := got.Content[0].(*mcp.TextContent)
	if tc.Text != "ok" {
		t.Errorf("text = %q, want %q", tc.Text, "ok")
	}
}

// TestDefaultFormatResult_JSONResult verifies JSON serialization for non-nil.
func TestDefaultFormatResult_JSON(t *testing.T) {
	got := defaultFormatResult(map[string]int{"count": 5})
	tc := got.Content[0].(*mcp.TextContent)
	var m map[string]int
	if err := json.Unmarshal([]byte(tc.Text), &m); err != nil {
		t.Fatalf("result is not valid JSON: %v", err)
	}
	if m["count"] != 5 {
		t.Errorf("count = %d, want 5", m["count"])
	}
}

// ValidActionsString.

// TestValidActionsString verifies sorted comma-separated output.
func TestValidActionsString(t *testing.T) {
	routes := ActionMap{
		"delete": Route(nil),
		"create": Route(nil),
		"list":   Route(nil),
	}
	got := ValidActionsString(routes)
	if got != "create, delete, list" {
		t.Errorf("got %q, want %q", got, "create, delete, list")
	}
}

// MetaToolSchema.

// TestMetaToolSchema verifies the generated JSON Schema contains the
// action enum and params property.
func TestMetaToolSchema(t *testing.T) {
	routes := ActionMap{
		"get":  Route(nil),
		"list": Route(nil),
	}
	schema := MetaToolSchema(routes)
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("missing properties")
	}
	actionProp := props["action"].(map[string]any)
	enumVals := actionProp["enum"].([]string)
	if len(enumVals) != 2 || enumVals[0] != "get" || enumVals[1] != "list" {
		t.Errorf("enum = %v, want [get list]", enumVals)
	}
	required := schema["required"].([]any)
	if len(required) != 1 || required[0] != "action" {
		t.Errorf("required = %v, want [action]", required)
	}
}

// TestMetaToolSchema_OpaqueDefault verifies that the default opaque mode
// does NOT emit a oneOf branch list and keeps params as an open object.
func TestMetaToolSchema_OpaqueDefault(t *testing.T) {
	routes := ActionMap{
		"get":  Route(nil),
		"list": Route(nil),
	}
	schema := MetaToolSchema(routes)
	if _, has := schema["oneOf"]; has {
		t.Error("opaque schema should not contain oneOf")
	}
	props := schema["properties"].(map[string]any)
	paramsProp := props["params"].(map[string]any)
	if paramsProp["additionalProperties"] != true {
		t.Errorf("params.additionalProperties = %v, want true", paramsProp["additionalProperties"])
	}
	desc, _ := paramsProp["description"].(string)
	if desc != metaToolParamsDescription {
		t.Errorf("params.description = %q, want %q", desc, metaToolParamsDescription)
	}
	if !strings.Contains(desc, "gitlab://tools/{tool}.{action}") {
		t.Error("params.description should mention the schema resource URI")
	}
	if strings.Contains(desc, "unknown keys") {
		t.Error("params.description should avoid wording that conflicts with openWorldHint")
	}
}

// metaDefinition returns the params schema a compact or full envelope serves
// for action under $defs, failing the test when the envelope does not have
// that shape.
func metaDefinition(t *testing.T, schema map[string]any, action string) map[string]any {
	t.Helper()
	definitions, ok := schema["$defs"].(map[string]any)
	if !ok {
		t.Fatalf("$defs = %#v, want a definition per action", schema["$defs"])
	}
	params, ok := definitions[action].(map[string]any)
	if !ok {
		t.Fatalf("$defs[%q] = %#v, want the params schema of the action", action, definitions[action])
	}
	return params
}

// TestBuildMetaToolSchema_FullDefinesEachActionsParams verifies that full mode
// defines one params schema per action under $defs, named after it, keeping
// the reflected schema whole, describes params as held to it, and serves no
// oneOf, whose failure names no field.
func TestBuildMetaToolSchema_FullDefinesEachActionsParams(t *testing.T) {
	routes := ActionMap{
		"create": RouteAction[testInput, testOutput](nil, nil),
		"get":    RouteAction[testInput, testOutput](nil, nil),
	}
	schema := BuildMetaToolSchema(routes, MetaParamSchemaFull)

	if _, has := schema["oneOf"]; has {
		t.Error("full mode should not emit a oneOf, whose failure names no field")
	}
	for _, action := range []string{"create", "get"} {
		t.Run(action, func(t *testing.T) {
			params := metaDefinition(t, schema, action)
			_, hasType := params["type"]
			_, hasProps := params["properties"]
			if !hasType || !hasProps {
				t.Errorf("$defs[%q] lacks the reflected type and properties: %v", action, params)
			}
		})
	}
	description, _ := schema["properties"].(map[string]any)["params"].(map[string]any)["description"].(string)
	if description != metaToolInlineParamsDescription {
		t.Errorf("params.description = %q, want the one naming $defs", description)
	}
}

// TestBuildMetaToolSchema_CompactStripsDescriptions verifies that compact
// mode drops description strings from params property entries.
func TestBuildMetaToolSchema_CompactStripsDescriptions(t *testing.T) {
	routes := ActionMap{
		"get": RouteAction[testInput, testOutput](nil, nil),
	}
	schema := BuildMetaToolSchema(routes, MetaParamSchemaCompact)

	if definitions, _ := schema["$defs"].(map[string]any); len(definitions) != 1 {
		t.Fatalf("$defs = %#v, want one definition", schema["$defs"])
	}
	paramsBranch := metaDefinition(t, schema, "get")
	if paramsBranch["additionalProperties"] != true {
		t.Errorf("compact params.additionalProperties = %v, want true", paramsBranch["additionalProperties"])
	}
	props, ok := paramsBranch["properties"].(map[string]any)
	if !ok {
		t.Fatalf("compact params has no properties map: %v", paramsBranch)
	}
	for name, raw := range props {
		entry := raw.(map[string]any)
		if _, hasDesc := entry["description"]; hasDesc {
			t.Errorf("compact field %q retains description", name)
		}
	}
}

// TestBuildMetaToolSchema_EveryMode_CarriesNoRootCombinator verifies that the
// meta envelope carries no combinator and no conditional at its root under
// any parameter-schema mode.
//
// The compact and full modes held each action's params to its schema through
// a root allOf of if/then conditionals, and the Anthropic Messages API refuses
// a tool whose input_schema has an allOf at the top level, failing the whole
// request with it: under either mode every request that carried a meta tool
// failed, from a client passing its schemas to that API as they are.
func TestBuildMetaToolSchema_EveryMode_CarriesNoRootCombinator(t *testing.T) {
	routes := ActionMap{
		"create": RouteAction[testInput, testOutput](nil, nil),
		"get":    RouteAction[testInput, testOutput](nil, nil),
	}
	for _, mode := range []string{MetaParamSchemaOpaque, MetaParamSchemaCompact, MetaParamSchemaFull} {
		t.Run(mode, func(t *testing.T) {
			schema := BuildMetaToolSchema(routes, mode)
			for _, keyword := range []string{"allOf", "anyOf", "oneOf", "not", "if", "then", "else"} {
				if value, present := schema[keyword]; present {
					t.Errorf("%s envelope carries %s at its root: %#v", mode, keyword, value)
				}
			}
		})
	}
}

// TestBuildMetaToolSchema_InlineModes_DefineEachActionsParams verifies that
// compact and full serve each action's params schema under $defs, named after
// the action, and opaque serves none: the schema the conditionals used to hold
// a call to, full as gitlab://tools serves it and compact cut down to names,
// types and enums.
func TestBuildMetaToolSchema_InlineModes_DefineEachActionsParams(t *testing.T) {
	routes := ActionMap{
		"create": RouteAction[testInput, testOutput](nil, nil),
		"delete": DestructiveAction[testInput, testOutput](nil, nil),
	}
	cases := []struct {
		mode string
		want func(ActionRoute) map[string]any
	}{
		{mode: MetaParamSchemaFull, want: MetaActionSchema},
		{mode: MetaParamSchemaCompact, want: func(route ActionRoute) map[string]any { return compactParamsSchema(MetaActionSchema(route)) }},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			defs, ok := BuildMetaToolSchema(routes, tc.mode)["$defs"].(map[string]any)
			if !ok || len(defs) != len(routes) {
				t.Fatalf("%s $defs = %#v, want one entry per action", tc.mode, defs)
			}
			for name, route := range routes {
				if got := defs[name]; !reflect.DeepEqual(got, tc.want(route)) {
					t.Errorf("%s $defs[%q] = %#v, want %#v", tc.mode, name, got, tc.want(route))
				}
			}
		})
	}
	if defs, present := BuildMetaToolSchema(routes, MetaParamSchemaOpaque)["$defs"]; present {
		t.Errorf("opaque envelope $defs = %#v, want none", defs)
	}
}

// TestBuildMetaToolSchema_UnknownModeFallsBackToOpaque verifies unknown
// modes silently degrade to the opaque envelope.
func TestBuildMetaToolSchema_UnknownModeFallsBackToOpaque(t *testing.T) {
	routes := ActionMap{"get": Route(nil)}
	schema := BuildMetaToolSchema(routes, "verbose")
	if _, has := schema["$defs"]; has {
		t.Error("unknown mode should not emit the per-action definitions")
	}
}

// TestMetaToolDescriptionPrefix_FormatsLiteralExample checks that the prefix
// embeds a representative action and the resource pointer for the given tool
// name. Empty routes return an empty string.
func TestMetaToolDescriptionPrefix_FormatsLiteralExample(t *testing.T) {
	routes := ActionMap{"create": Route(nil), "list": Route(nil), "delete": Route(nil)}
	got := MetaToolDescriptionPrefix("gitlab_widget", routes)

	wantExample := `Use {"action":"list","params":{...}}`
	if !strings.Contains(got, wantExample) {
		t.Errorf("prefix missing literal example, got: %q", got)
	}
	wantEnvelope := "only top-level keys are action and params"
	if !strings.Contains(got, wantEnvelope) {
		t.Errorf("prefix missing envelope guidance, got: %q", got)
	}
	wantPointer := "Action params schema: gitlab://tools/gitlab_widget.<action>"
	if !strings.Contains(got, wantPointer) {
		t.Errorf("prefix missing resource pointer, got: %q", got)
	}
	if !strings.HasSuffix(got, "\n\n") {
		t.Errorf("prefix should end with blank line separator, got: %q", got)
	}

	if MetaToolDescriptionPrefix("gitlab_empty", ActionMap{}) != "" {
		t.Error("empty routes should yield empty prefix")
	}
}

// TestMetaToolDescriptionPrefix_PrefersReadableExampleAction verifies the
// usage example prefers a read action over a mutating action when both are
// available.
func TestMetaToolDescriptionPrefix_PrefersReadableExampleAction(t *testing.T) {
	routes := ActionMap{"archive": Route(nil), "create": Route(nil), "delete": Route(nil), "get": Route(nil), "update": Route(nil)}
	got := MetaToolDescriptionPrefix("gitlab_widget", routes)

	if !strings.Contains(got, `Use {"action":"get","params":{...}}`) {
		t.Fatalf("prefix action example = %q, want get", got)
	}
}

// TestMetaToolDescriptionPrefix_IncludesParameterGuidance verifies generated
// guidance appears only when routes define role-sensitive parameter metadata.
func TestMetaToolDescriptionPrefix_IncludesParameterGuidance(t *testing.T) {
	guidance := map[string]ParameterGuidance{
		"project_id": {
			SemanticRole:     "scope_owner_project",
			ValueSource:      "Owning project whose allowlist is being changed.",
			CommonConfusions: []string{"Do not use the project being removed as project_id."},
		},
	}
	routes := ActionMap{
		"token_scope_remove_project": Route(nil).WithParameterGuidance(guidance),
	}
	guidance["project_id"] = ParameterGuidance{SemanticRole: "changed"}

	got := MetaToolDescriptionPrefix("gitlab_job", routes)
	for _, want := range []string{
		"Parameter guidance:",
		"token_scope_remove_project.project_id: scope_owner_project",
		"Source: Owning project whose allowlist is being changed.",
		"Avoid: Do not use the project being removed as project_id.",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Fatalf("prefix missing %q: %q", want, got)
			}
		})
	}

	description := got + "Manage GitLab CI job token scope."
	if stripped := strippedWithin(t, description); stripped != "Manage GitLab CI job token scope." {
		t.Fatalf("StripMetaToolDescriptionPrefix() = %q, want base description", stripped)
	}
}

// TestMetaToolDescriptionPrefix_IncludesActionGuidance verifies generated
// descriptions surface per-action usage hints for meta-tool selection.
func TestMetaToolDescriptionPrefix_IncludesActionGuidance(t *testing.T) {
	routes := ActionMap{
		"metadata_get": Route(nil).WithUsage("Read GitLab instance metadata such as version and revision."),
		"settings_get": Route(nil).WithUsage("Read current GitLab application settings."),
	}

	got := MetaToolDescriptionPrefix("gitlab_admin", routes)
	for _, want := range []string{
		"Action guidance:",
		"metadata_get: Read GitLab instance metadata such as version and revision.",
		"settings_get: Read current GitLab application settings.",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Fatalf("prefix missing %q: %q", want, got)
			}
		})
	}

	description := got + "Manage GitLab instance administration."
	if stripped := strippedWithin(t, description); stripped != "Manage GitLab instance administration." {
		t.Fatalf("StripMetaToolDescriptionPrefix() = %q, want base description", stripped)
	}
}

// TestMetaToolDescriptionPrefix_SaysHowAGuidanceIDIsCalled verifies that a
// meta tool whose description carries guidance says how the canonical IDs
// that guidance names are called on this surface (issue 1325): the meta tool's
// action argument takes the part after the dot, on the tool the part before it
// names, and refuses the dotted ID itself, while an ID whose tool takes no
// action, as discover_project.resolve's does not, names that tool itself.
// Parameter guidance names IDs too, so it carries the sentence on its own. A
// tool with no guidance names no ID and carries no such sentence. The header
// still strips whole.
func TestMetaToolDescriptionPrefix_SaysHowAGuidanceIDIsCalled(t *testing.T) {
	const rule = `A domain.action ID below is the action after the dot on the gitlab_<domain> tool, ` +
		`or that tool itself where it takes no action, so issue.list is {"action":"list"} on this one.`
	cases := []struct {
		name   string
		routes ActionMap
	}{
		{name: "action guidance", routes: ActionMap{
			"list": Route(nil).WithUsage("List issues. Use issue.get for one of them."),
			"get":  Route(nil),
		}},
		{name: "parameter guidance alone", routes: ActionMap{
			"list": Route(nil).WithParameterGuidance(map[string]ParameterGuidance{
				"project_id": {CommonConfusions: []string{"Do not call discover_project.resolve for a path."}},
			}),
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := MetaToolDescriptionPrefix("gitlab_issue", tc.routes)
			if !strings.Contains(got, "Action params schema: gitlab://tools/gitlab_issue.<action>. "+rule+"\n") {
				t.Errorf("prefix = %q, want the schema line to carry %q", got, rule)
			}
			if stripped := strippedWithin(t, got+"Manage issues."); stripped != "Manage issues." {
				t.Errorf("StripMetaToolDescriptionPrefix() = %q, want the base description", stripped)
			}
		})
	}

	if bare := MetaToolDescriptionPrefix("gitlab_issue", ActionMap{"list": Route(nil)}); strings.Contains(bare, "domain.action") {
		t.Errorf("prefix without guidance = %q, want no ID sentence", bare)
	}
}

// strippedWithin returns StripMetaToolDescriptionPrefix(description), failing
// the test rather than waiting for ever when the scan does not come back.
//
// Every description carrying a guidance section is stripped through here. The
// scan walks that section's bullets with an index it advances itself, and the
// loop above re-reads the line the index lands on, so a step in the wrong
// direction is not a wrong answer but no answer at all: the two hand the same
// line back and forth, and nothing that renders a tool description or a
// documentation summary ever returns. Unbounded, that ends the whole binary
// at its own timeout under whichever test was running; bounded, it is this
// call that fails, with the reason on it.
func strippedWithin(t *testing.T, description string) string {
	t.Helper()

	stripped := make(chan string, 1)
	go func() { stripped <- StripMetaToolDescriptionPrefix(description) }()
	select {
	case got := <-stripped:
		return got
	case <-time.After(10 * time.Second):
		t.Fatal("StripMetaToolDescriptionPrefix() did not return in 10s: the scan over the guidance section is not advancing")
		return ""
	}
}

// TestStripMetaToolDescriptionPrefix_StripsCurrentPrefix verifies the generated
// concise prefix is removed before documentation summaries are rendered.
func TestStripMetaToolDescriptionPrefix_StripsCurrentPrefix(t *testing.T) {
	description := MetaToolDescriptionPrefix("gitlab_issue", ActionMap{"create": Route(nil)}) + "Manage GitLab issues."

	got := StripMetaToolDescriptionPrefix(description)
	if got != "Manage GitLab issues." {
		t.Fatalf("StripMetaToolDescriptionPrefix() = %q, want real description", got)
	}
}

// TestStripMetaToolDescriptionPrefix_PreservesPrefixOnlyDescription verifies the
// defensive fallback for future callers that pass only the generated prefix.
func TestStripMetaToolDescriptionPrefix_PreservesPrefixOnlyDescription(t *testing.T) {
	description := MetaToolDescriptionPrefix("gitlab_issue", ActionMap{"create": Route(nil)})

	got := StripMetaToolDescriptionPrefix(description)
	if got != description {
		t.Fatalf("StripMetaToolDescriptionPrefix() = %q, want original description", got)
	}
}

// TestStripMetaToolDescriptionPrefix_StripsLegacyPrefix keeps README and llms
// generation compatible with descriptions emitted before the concise prefix.
func TestStripMetaToolDescriptionPrefix_StripsLegacyPrefix(t *testing.T) {
	description := "Example: {\"action\":\"create\",\"params\":{...}}\n" +
		"For the params schema of any action, read gitlab://tools/gitlab_issue.<action>.\n\n" +
		"Manage GitLab issues."

	got := StripMetaToolDescriptionPrefix(description)
	if got != "Manage GitLab issues." {
		t.Fatalf("StripMetaToolDescriptionPrefix() = %q, want real description", got)
	}
}

// TestStripMetaToolDescriptionPrefix_PreservesStandaloneExample verifies normal
// descriptions are left intact when only one generated-prefix line is present.
func TestStripMetaToolDescriptionPrefix_PreservesStandaloneExample(t *testing.T) {
	description := "Example: resolve this remote before listing projects. More details follow."

	got := StripMetaToolDescriptionPrefix(description)
	if got != description {
		t.Fatalf("StripMetaToolDescriptionPrefix() = %q, want original description", got)
	}
}

// TestStripMetaToolDescriptionPrefix_PreservesMultiLineWithoutPrefix verifies
// that a multi-line description that does not carry the generated meta-tool
// prefix is preserved unchanged (covers the !hasUsageExample || !hasSchemaHint
// branch).
func TestStripMetaToolDescriptionPrefix_PreservesMultiLineWithoutPrefix(t *testing.T) {
	description := "Use this tool to delete resources.\nFree-form documentation line."

	got := StripMetaToolDescriptionPrefix(description)
	if got != description {
		t.Fatalf("StripMetaToolDescriptionPrefix() = %q, want original description", got)
	}
}

// TestMakeMetaHandler_FinishesTheResult verifies that the meta-tool handler
// finishes its result the way every dispatcher does: the hints the Markdown
// carries are set on the typed output when its type declares next_steps, and
// left in the Markdown alone when it does not, since the structured output
// is validated against the schema the type declares and a spliced key would
// fail it. The text block carries the route's content kind.
func TestMakeMetaHandler_FinishesTheResult(t *testing.T) {
	type hinted struct {
		HintableOutput
		Items []string `json:"items"`
	}
	routes := ActionMap{
		"list": func() ActionRoute {
			r := Route(func(_ context.Context, _ map[string]any) (any, error) {
				return hinted{Items: []string{"x"}}, nil
			})
			r.ContentKind = ActionSpecContentList
			return r
		}(),
		"plain": Route(func(_ context.Context, _ map[string]any) (any, error) {
			return map[string]any{"items": []string{"x"}}, nil
		}),
		"pointer": Route(func(_ context.Context, _ map[string]any) (any, error) {
			return &hinted{Items: []string{"y"}}, nil
		}),
	}
	formatter := func(any) *mcp.CallToolResult {
		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: "## List\n\n---\n💡 **Next steps:**\n- View item\n"},
			},
		}
	}
	handler := MakeMetaHandler("test", routes, formatter)

	callResult, structured, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "list"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, ok := structured.(hinted)
	if !ok {
		t.Fatalf("structured output is %T, want the typed output", structured)
	}
	if len(out.NextSteps) != 1 || out.NextSteps[0] != "View item" || len(out.Items) != 1 {
		t.Errorf("structured output = %+v, want the hint set beside the items", out)
	}
	if ann := callResult.Content[0].(*mcp.TextContent).Annotations; ann != ContentList {
		t.Errorf("text block annotated %+v, want the list preset the route declares", ann)
	}

	_, plain, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "plain"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m, isMap := plain.(map[string]any); !isMap || len(m) != 1 {
		t.Errorf("structured output = %#v, want the map returned unchanged, since its type declares no next_steps", plain)
	}

	pointerResult, pointer, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "pointer"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p, isPointer := pointer.(*hinted); !isPointer || len(p.NextSteps) != 1 || p.NextSteps[0] != "View item" {
		t.Errorf("structured output = %+v, want the pointer with its hint set in place", pointer)
	}
	if ann := pointerResult.Content[0].(*mcp.TextContent).Annotations; ann != ContentAssistant {
		t.Errorf("text block annotated %+v, want the assistant default for a route declaring no kind", ann)
	}
}

// TestWrapActionWithRequest_UnmarshalError verifies that WrapActionWithRequest
// returns an error when params cannot be unmarshaled into the typed input.
func TestWrapActionWithRequest_UnmarshalError(t *testing.T) {
	fn := func(_ context.Context, _ *mcp.CallToolRequest, _ *gitlabclient.Client, in testInput) (testOutput, error) {
		return testOutput{Result: "should not reach"}, nil
	}
	action := WrapActionWithRequest(nil, fn)
	_, err := action(context.Background(), map[string]any{"name": 12345})
	if err == nil {
		t.Fatal("expected error for invalid params, got nil")
	}
}

// TestDefaultFormatResult_Unmarshalable verifies that defaultFormatResult
// falls back to fmt.Sprintf for types that cannot be JSON-marshaled.
func TestDefaultFormatResult_Unmarshalable(t *testing.T) {
	got := defaultFormatResult(func() {})
	tc, ok := got.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatal("expected TextContent")
	}
	if tc.Text == "" {
		t.Error("expected non-empty fallback text")
	}
}

// TestMakeMetaHandler_DestructiveActionConfirmBypass verifies that
// MakeMetaHandler intercepts destructive actions with confirmation,
// and that the "confirm" param bypasses the prompt.
func TestMakeMetaHandler_DestructiveActionConfirmBypass(t *testing.T) {
	called := false
	routes := ActionMap{
		"delete": DestructiveRoute(func(_ context.Context, _ map[string]any) (any, error) {
			called = true
			return map[string]string{"status": "deleted"}, nil
		}),
	}
	handler := MakeMetaHandler("test_tool", routes, nil)

	// With "confirm": true, the action should proceed without elicitation.
	input := MetaToolInput{
		Action: "delete",
		Params: map[string]any{"id": float64(1), "confirm": true},
	}
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "test_tool"}}
	result, _, err := handler(context.Background(), req, input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !called {
		t.Error("handler was not called — confirmation should have been bypassed")
	}
	if result == nil {
		t.Fatal("result is nil")
	}
}

// TestMakeMetaHandler_DestructiveAction_ForgedRequestState_IsAProtocolError
// verifies what the meta dispatcher does when the confirmation guard cannot
// run: a requestState this server never issued is the client's fault, so it
// goes out as a JSON-RPC invalid-params error with no tool result beside it,
// and the destructive route does not run.
func TestMakeMetaHandler_DestructiveAction_ForgedRequestState_IsAProtocolError(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "false")
	called := false
	routes := ActionMap{
		"delete": DestructiveRoute(func(_ context.Context, _ map[string]any) (any, error) {
			called = true
			return map[string]string{"status": "deleted"}, nil
		}),
	}
	handler := MakeMetaHandler("test_tool", routes, nil)

	result, out, err := handler(context.Background(), forgedRequestState("test_tool"),
		MetaToolInput{Action: "delete", Params: map[string]any{"id": float64(1)}})

	rpcErr, ok := errors.AsType[*jsonrpc.Error](err)
	if !ok || rpcErr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("handler() error = %v, want a JSON-RPC invalid-params error", err)
	}
	if result != nil || out != nil {
		t.Errorf("handler() = (%+v, %+v), want no tool result beside the protocol error", result, out)
	}
	if called {
		t.Error("the destructive route ran although its confirmation could not be read")
	}
}

// TestMakeMetaHandler_DestructiveActionYOLOMode verifies that GITLAB_MCP_YOLO_MODE
// bypasses confirmation for destructive meta-tool actions.
func TestMakeMetaHandler_DestructiveActionYOLOMode(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")

	called := false
	routes := ActionMap{
		"token_revoke": DestructiveRoute(func(_ context.Context, _ map[string]any) (any, error) {
			called = true
			return map[string]string{"status": "revoked"}, nil
		}),
	}
	handler := MakeMetaHandler("test_tool", routes, nil)
	input := MetaToolInput{Action: "token_revoke", Params: map[string]any{}}
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "test_tool"}}
	_, _, err := handler(context.Background(), req, input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !called {
		t.Error("handler was not called — GITLAB_MCP_YOLO_MODE should bypass confirmation")
	}
}

// TestMakeMetaHandler_NonDestructiveSkipsConfirm verifies that non-destructive
// actions are dispatched without any confirmation prompt.
func TestMakeMetaHandler_NonDestructiveSkipsConfirm(t *testing.T) {
	called := false
	routes := ActionMap{
		"list": Route(func(_ context.Context, _ map[string]any) (any, error) {
			called = true
			return []string{"a", "b"}, nil
		}),
	}
	handler := MakeMetaHandler("test_tool", routes, nil)
	input := MetaToolInput{Action: "list", Params: map[string]any{}}
	_, _, err := handler(context.Background(), &mcp.CallToolRequest{}, input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !called {
		t.Error("handler was not called")
	}
}

// TestMakeMetaHandler_DestructiveNoElicitation verifies that when the client
// does not support elicitation, destructive actions fail closed: the handler
// must not run, and the error result must instruct the caller to re-send
// with confirm=true. With confirm=true the same call proceeds.
func TestMakeMetaHandler_DestructiveNoElicitation(t *testing.T) {
	called := false
	routes := ActionMap{
		"delete": DestructiveRoute(func(_ context.Context, _ map[string]any) (any, error) {
			called = true
			return map[string]string{"status": "deleted"}, nil
		}),
	}
	handler := MakeMetaHandler("test_tool", routes, nil)
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "test_tool"}}

	result, _, err := handler(context.Background(), req, MetaToolInput{Action: "delete", Params: map[string]any{}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if called {
		t.Fatal("handler was called — destructive action must fail closed when elicitation is unsupported")
	}
	if result == nil || !result.IsError {
		t.Fatalf("result = %+v, want fail-closed error result", result)
	}
	if tc, ok := result.Content[0].(*mcp.TextContent); !ok || !strings.Contains(tc.Text, "confirm=true") {
		t.Errorf("guard result content = %+v, want confirm=true instruction", result.Content[0])
	}

	_, _, err = handler(context.Background(), req, MetaToolInput{Action: "delete", Params: map[string]any{"confirm": true}})
	if err != nil {
		t.Fatalf("unexpected error with confirm=true: %v", err)
	}
	if !called {
		t.Error("handler was not called — confirm=true must bypass the guard")
	}
}

// TestMakeMetaHandler_RouteOwnPendingInputIsReturnedAsResult verifies the
// multi round-trip pending-input branch that MakeMetaHandler applies to its
// *own* action dispatch — distinct from the generic destructive-confirm
// guard (TestMakeMetaHandler_DestructiveActionConfirmBypass and friends),
// which returns its pending result from an earlier point in the handler
// and never reaches this branch. Here the route itself (a non-destructive
// action) performs its own elicitation exchange via elicitation.FlowFromRequest
// and reports the pending state through an *elicitation.InputRequiredError,
// exactly as a route with elicitation needs beyond the generic destructive
// prompt would. MakeMetaHandler must unwrap that error via
// InputRequiredResultFromError and hand the input-required result straight
// back to the client so the SDK's multi round-trip machinery can answer it
// and retry — without ever surfacing it as a Go error.
func TestMakeMetaHandler_RouteOwnPendingInputIsReturnedAsResult(t *testing.T) {
	var elicited int
	routes := ActionMap{
		"needs_input": Route(func(ctx context.Context, _ map[string]any) (any, error) {
			req := RequestFromContext(ctx)
			flow, err := elicitation.FlowFromRequest(ctx, req)
			if err != nil {
				return nil, err
			}
			confirmed, confirmErr := flow.Confirm(ctx, "own-exchange", i18n.Verbatim("Proceed with side effect?"))
			if confirmErr != nil {
				if errors.Is(confirmErr, elicitation.ErrInputPending) {
					elicited++
					return nil, flow.PendingError()
				}
				return nil, confirmErr
			}
			if !confirmed {
				return nil, errors.New("declined")
			}
			return map[string]string{"status": "done"}, nil
		}),
	}

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	AddMetaTool(server, "meta_pending", "Test route-owned pending input.", routes, nil, nil)

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Wait() })

	var answered int
	client := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			answered++
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirmed": true}}, nil
		},
	})
	clientSession, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })

	result, err := clientSession.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "meta_pending",
		Arguments: map[string]any{"action": "needs_input", "params": map[string]any{}},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if result.IsError {
		t.Fatalf("result = %+v, want successful execution after the pending round trip", result)
	}
	if elicited != 1 {
		t.Errorf("elicited = %d, want exactly 1 (the pending branch runs once, before the answer is available)", elicited)
	}
	if answered != 1 {
		t.Errorf("answered = %d, want exactly 1 elicitation round trip", answered)
	}
	tc, ok := result.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(tc.Text, "done") {
		t.Fatalf("result content = %+v, want the route's final success payload", result.Content[0])
	}
}

// TestRoute_CreatesNonDestructiveRoute verifies that Route() creates an
// ActionRoute with Destructive=false.
func TestRoute_CreatesNonDestructiveRoute(t *testing.T) {
	fn := func(_ context.Context, _ map[string]any) (any, error) { return struct{}{}, nil }
	r := Route(fn)
	if r.Destructive {
		t.Error("Route() should create non-destructive route")
	}
	if r.Handler == nil {
		t.Error("Route() should set Handler")
	}
}

// TestDestructiveRoute_CreatesDestructiveRoute verifies that DestructiveRoute()
// creates an ActionRoute with Destructive=true.
func TestDestructiveRoute_CreatesDestructiveRoute(t *testing.T) {
	fn := func(_ context.Context, _ map[string]any) (any, error) { return struct{}{}, nil }
	r := DestructiveRoute(fn)
	if !r.Destructive {
		t.Error("DestructiveRoute() should create destructive route")
	}
	if r.Handler == nil {
		t.Error("DestructiveRoute() should set Handler")
	}
}

// TestRouteRequestFunc_InvokesHandlerWithRequest verifies request-aware routes
// decode input, attach schemas, and forward the MCP request from context.
func TestRouteRequestFunc_InvokesHandlerWithRequest(t *testing.T) {
	request := &mcp.CallToolRequest{}
	var receivedRequest *mcp.CallToolRequest
	route := RouteRequestFunc(func(_ context.Context, req *mcp.CallToolRequest, input routeRequestTestInput) (testOutput, error) {
		receivedRequest = req
		return testOutput{Result: input.Name}, nil
	})

	if route.Destructive {
		t.Fatal("RouteRequestFunc() Destructive = true, want false")
	}
	if route.InputSchema == nil || route.OutputSchema == nil || route.InputType == nil {
		t.Fatalf("route schemas/input type must be populated: %+v", route)
	}

	result, err := route.Handler(ContextWithRequest(context.Background(), request), map[string]any{"name": "project", "id": float64(7)})
	if err != nil {
		t.Fatalf("route handler error = %v", err)
	}
	output, ok := result.(testOutput)
	if !ok || output.Result != "project" {
		t.Fatalf("route handler result = %#v, want project output", result)
	}
	if receivedRequest != request {
		t.Fatalf("received request = %p, want %p", receivedRequest, request)
	}
}

// TestRouteRequestFunc_InvalidParamsReturnsZero verifies typed route wrappers
// return the zero output value when decoding input fails.
func TestRouteRequestFunc_InvalidParamsReturnsZero(t *testing.T) {
	route := RouteRequestFunc(func(_ context.Context, _ *mcp.CallToolRequest, input routeRequestTestInput) (testOutput, error) {
		return testOutput{Result: input.Name}, nil
	})

	result, err := route.Handler(context.Background(), map[string]any{"id": []any{"bad"}})
	if err == nil {
		t.Fatal("route handler error = nil, want decode error")
	}
	if result != (testOutput{}) {
		t.Fatalf("route handler result = %#v, want zero testOutput", result)
	}
}

// TestDestructiveFunc_SetsDestructive verifies DestructiveFunc keeps typed
// route behavior while marking the route as destructive.
func TestDestructiveFunc_SetsDestructive(t *testing.T) {
	route := DestructiveFunc(func(_ context.Context, input destructiveFuncTestInput) (testOutput, error) {
		return testOutput{Result: input.Name}, nil
	})
	if !route.Destructive {
		t.Fatal("DestructiveFunc() Destructive = false, want true")
	}

	result, err := route.Handler(context.Background(), map[string]any{"name": "delete", "id": float64(1)})
	if err != nil {
		t.Fatalf("route handler error = %v", err)
	}
	output, ok := result.(testOutput)
	if !ok || output.Result != "delete" {
		t.Fatalf("route handler result = %#v, want delete output", result)
	}
}

// TestDeriveAnnotations_AllNonDestructive verifies that DeriveAnnotations returns
// NonDestructiveMetaAnnotations when no route is destructive.
func TestDeriveAnnotations_AllNonDestructive(t *testing.T) {
	routes := ActionMap{
		"list":   Route(func(_ context.Context, _ map[string]any) (any, error) { return struct{}{}, nil }),
		"get":    Route(func(_ context.Context, _ map[string]any) (any, error) { return struct{}{}, nil }),
		"create": Route(func(_ context.Context, _ map[string]any) (any, error) { return struct{}{}, nil }),
	}
	ann := DeriveAnnotations(routes)
	if ann.DestructiveHint == nil || *ann.DestructiveHint != false {
		t.Error("all non-destructive routes should produce DestructiveHint=false")
	}
}

// TestDeriveAnnotations_HasDestructive verifies that DeriveAnnotations returns
// MetaAnnotations when at least one route is destructive.
func TestDeriveAnnotations_HasDestructive(t *testing.T) {
	routes := ActionMap{
		"list":   Route(func(_ context.Context, _ map[string]any) (any, error) { return struct{}{}, nil }),
		"delete": DestructiveRoute(func(_ context.Context, _ map[string]any) (any, error) { return struct{}{}, nil }),
	}
	ann := DeriveAnnotations(routes)
	if ann.DestructiveHint == nil || *ann.DestructiveHint != true {
		t.Error("routes with destructive action should produce DestructiveHint=true")
	}
}

// TestDeriveAnnotations_EmptyMap verifies that DeriveAnnotations handles an empty
// ActionMap gracefully (no destructive routes → NonDestructiveMetaAnnotations).
func TestDeriveAnnotations_EmptyMap(t *testing.T) {
	ann := DeriveAnnotations(ActionMap{})
	if ann.DestructiveHint == nil || *ann.DestructiveHint != false {
		t.Error("empty map should produce DestructiveHint=false")
	}
}

// TestDeriveAnnotations_LeavesTitleUnset verifies that route-derived
// annotations carry the destructive hint but no Title, for both destructive
// and non-destructive route maps. The meta-tool's own top-level Title is the
// display name under MCP 2025-06-18, so duplicating it into
// Annotations.Title would only repeat the string in every tools/list response.
func TestDeriveAnnotations_LeavesTitleUnset(t *testing.T) {
	noop := func(_ context.Context, _ map[string]any) (any, error) { return struct{}{}, nil }

	t.Run("non-destructive routes produce DestructiveHint=false and no title", func(t *testing.T) {
		routes := ActionMap{"list": Route(noop), "get": Route(noop)}
		ann := DeriveAnnotations(routes)
		if ann.Title != "" {
			t.Errorf("Title = %q, want empty: the tool's top-level Title supersedes it", ann.Title)
		}
		if ann.DestructiveHint == nil || *ann.DestructiveHint != false {
			t.Error("non-destructive routes should produce DestructiveHint=false")
		}
	})

	t.Run("destructive routes produce DestructiveHint=true and no title", func(t *testing.T) {
		routes := ActionMap{"list": Route(noop), "delete": DestructiveRoute(noop)}
		ann := DeriveAnnotations(routes)
		if ann.Title != "" {
			t.Errorf("Title = %q, want empty: the tool's top-level Title supersedes it", ann.Title)
		}
		if ann.DestructiveHint == nil || *ann.DestructiveHint != true {
			t.Error("destructive routes should produce DestructiveHint=true")
		}
	})
}

// TestCopyReadOnlyMetaAnnotations verifies that CopyReadOnlyMetaAnnotations
// returns a copy of ReadOnlyMetaAnnotations with all read-only fields
// preserved and no Title, and that the shared singleton is not mutated.
// Annotations.Title is intentionally left unset: the tool carries a top-level
// Title, which takes precedence over it under MCP 2025-06-18.
func TestCopyReadOnlyMetaAnnotations(t *testing.T) {
	ann := CopyReadOnlyMetaAnnotations()

	if ann.Title != "" {
		t.Errorf("Title = %q, want empty: the tool's top-level Title supersedes it", ann.Title)
	}
	if ann == ReadOnlyMetaAnnotations {
		t.Error("returned the shared singleton instead of a copy")
	}
	if !ann.ReadOnlyHint {
		t.Error("ReadOnlyHint should be true")
	}
	if !ann.IdempotentHint {
		t.Error("IdempotentHint should be true")
	}
	if ann.DestructiveHint == nil || *ann.DestructiveHint != false {
		t.Error("DestructiveHint should be false")
	}
	if ann.OpenWorldHint == nil || *ann.OpenWorldHint != true {
		t.Error("OpenWorldHint should be true")
	}

	// Verify the shared singleton was not mutated.
	if ReadOnlyMetaAnnotations.Title != "" {
		t.Errorf("singleton Title mutated to %q, want empty", ReadOnlyMetaAnnotations.Title)
	}
}

// TestAddMetaTool_NilServerDoesNotPanic verifies nil-server registration is a
// no-op for callers that build optional tool surfaces.
func TestAddMetaTool_NilServerDoesNotPanic(t *testing.T) {
	routes := ActionMap{
		"list": Route(func(_ context.Context, _ map[string]any) (any, error) { return struct{}{}, nil }),
	}

	AddMetaTool(nil, "gitlab_capture_noop", "Capture noop.", routes, nil, nil)
	AddReadOnlyMetaTool(nil, "gitlab_capture_readonly_noop", "Capture readonly noop.", routes, nil, nil)
}

// TestAddMetaTool_RegistersSharedMetadata verifies the shared registration
// helper applies the same metadata contract used by all action-dispatched
// meta-tools.
func TestAddMetaTool_RegistersSharedMetadata(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	routes := ActionMap{
		"delete": DestructiveRoute(func(_ context.Context, _ map[string]any) (any, error) {
			return struct{}{}, nil
		}),
	}

	AddMetaTool(server, "gitlab_test_meta", "Manage test metadata.", routes, nil, nil)

	tool := findTool(t, listToolsViaClient(t, server), "gitlab_test_meta")
	if !strings.Contains(tool.Description, "gitlab://tools/gitlab_test_meta.<action>") {
		t.Errorf("description missing schema resource hint: %q", tool.Description)
	}
	if !strings.Contains(tool.Description, "Manage test metadata.") {
		t.Errorf("description missing supplied body: %q", tool.Description)
	}
	if tool.Annotations == nil || tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint != true {
		t.Fatal("destructive meta-tool should have DestructiveHint=true")
	}
	if tool.Title != "Test Meta" {
		t.Errorf("tool title = %q, want %q", tool.Title, "Test Meta")
	}
	if tool.Annotations.Title != "" {
		t.Errorf("annotation title = %q, want empty: the top-level Title supersedes it", tool.Annotations.Title)
	}
	if tool.InputSchema == nil {
		t.Fatal("input schema is nil")
	}
	if tool.OutputSchema == nil {
		t.Fatal("output schema is nil")
	}
}

// TestAddReadOnlyMetaTool_RegistersReadOnlyMetadata verifies the read-only
// helper preserves read-only annotations while sharing the common schema and
// description contract.
func TestAddReadOnlyMetaTool_RegistersReadOnlyMetadata(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	routes := ActionMap{
		"list": Route(func(_ context.Context, _ map[string]any) (any, error) {
			return struct{}{}, nil
		}),
	}

	AddReadOnlyMetaTool(server, "gitlab_test_read", "List test metadata.", routes, nil, nil)

	tool := findTool(t, listToolsViaClient(t, server), "gitlab_test_read")
	if !strings.Contains(tool.Description, "gitlab://tools/gitlab_test_read.<action>") {
		t.Errorf("description missing schema resource hint: %q", tool.Description)
	}
	if tool.Annotations == nil {
		t.Fatal("annotations are nil")
	}
	if !tool.Annotations.ReadOnlyHint {
		t.Error("ReadOnlyHint should be true")
	}
	if !tool.Annotations.IdempotentHint {
		t.Error("IdempotentHint should be true")
	}
	if tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint != false {
		t.Error("DestructiveHint should be false")
	}
	if tool.Title != "Test Read" {
		t.Errorf("tool title = %q, want %q", tool.Title, "Test Read")
	}
	if tool.Annotations.Title != "" {
		t.Errorf("annotation title = %q, want empty: the top-level Title supersedes it", tool.Annotations.Title)
	}
}

// TestMakeMetaHandler_MetadataDestructive_TriggersConfirm verifies that
// MakeMetaHandler reads route.Destructive to determine confirmation requirement.
func TestMakeMetaHandler_MetadataDestructive_TriggersConfirm(t *testing.T) {
	called := false
	routes := ActionMap{
		"delete": DestructiveRoute(func(_ context.Context, _ map[string]any) (any, error) {
			called = true
			return "ok", nil
		}),
	}
	handler := MakeMetaHandler("test_tool", routes, nil)
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "test_tool"}}

	// Without confirm=true and without elicitation support, the destructive
	// route must fail closed before reaching the handler.
	result, _, err := handler(context.Background(), req, MetaToolInput{Action: "delete", Params: map[string]any{"id": float64(1)}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if called {
		t.Fatal("handler was called without confirmation")
	}
	if result == nil || !result.IsError {
		t.Fatalf("result = %+v, want fail-closed error result", result)
	}
	// The refusal opens with the question a person would have been asked,
	// in English for the model, and that question is the one asked before it
	// became a catalog message.
	const question = "Confirm test_tool/delete? This action may be irreversible."
	if text, _ := result.Content[0].(*mcp.TextContent); text == nil || !strings.Contains(text.Text, question) {
		t.Errorf("refusal = %+v, want it to carry %q", result.Content[0], question)
	}

	// confirm=true bypasses the guard and reaches the handler.
	result, _, err = handler(context.Background(), req, MetaToolInput{Action: "delete", Params: map[string]any{"id": float64(1), "confirm": true}})
	if err != nil {
		t.Fatalf("unexpected error with confirm=true: %v", err)
	}
	if !called {
		t.Error("handler was not called with confirm=true")
	}
	if result == nil {
		t.Fatal("result is nil")
	}
}

// TestMakeMetaHandler_NonDestructive_SkipsConfirm verifies that non-destructive
// routes do not trigger confirmation.
func TestMakeMetaHandler_NonDestructive_SkipsConfirm(t *testing.T) {
	called := false
	routes := ActionMap{
		"list": Route(func(_ context.Context, _ map[string]any) (any, error) {
			called = true
			return []string{"a", "b"}, nil
		}),
	}
	handler := MakeMetaHandler("test_tool", routes, nil)
	input := MetaToolInput{Action: "list", Params: map[string]any{}}
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "test_tool"}}

	result, _, err := handler(context.Background(), req, input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !called {
		t.Error("handler was not called")
	}
	if result == nil {
		t.Fatal("result is nil")
	}
}

// Composite wrapper metadata tests — verify that every wrapper type correctly
// sets (or clears) the Destructive flag on the resulting ActionRoute.

// TestCompositeWrappers_DestructiveMetadata verifies that all eight Route/DestructiveRoute
// wrapper functions produce ActionRoutes with the correct Destructive flag.
func TestCompositeWrappers_DestructiveMetadata(t *testing.T) {
	typedFn := func(_ context.Context, _ *gitlabclient.Client, _ testInput) (testOutput, error) {
		return testOutput{}, nil
	}
	voidFn := func(_ context.Context, _ *gitlabclient.Client, _ testInput) error {
		return nil
	}
	reqFn := func(_ context.Context, _ *mcp.CallToolRequest, _ *gitlabclient.Client, _ testInput) (testOutput, error) {
		return testOutput{}, nil
	}
	rawFn := func(_ context.Context, _ map[string]any) (any, error) { return struct{}{}, nil }

	tests := []struct {
		name            string
		route           ActionRoute
		wantDestructive bool
	}{
		{"Route", Route(rawFn), false},
		{"DestructiveRoute", DestructiveRoute(rawFn), true},
		{"RouteAction", RouteAction(nil, typedFn), false},
		{"RouteVoidAction", RouteVoidAction(nil, voidFn), false},
		{"RouteActionWithRequest", RouteActionWithRequest(nil, reqFn), false},
		{"DestructiveAction", DestructiveAction(nil, typedFn), true},
		{"DestructiveVoidAction", DestructiveVoidAction(nil, voidFn), true},
		{"DestructiveActionWithRequest", DestructiveActionWithRequest(nil, reqFn), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.route.Destructive != tt.wantDestructive {
				t.Errorf("Destructive = %v, want %v", tt.route.Destructive, tt.wantDestructive)
			}
			if tt.route.Handler == nil {
				t.Errorf("Handler is nil")
			}
		})
	}
}

// TestDeriveAnnotations_WithCompositeWrappers verifies that DeriveAnnotations
// correctly detects destructive routes produced by composite wrappers in a
// mixed route map (simulating real registration patterns).
func TestDeriveAnnotations_WithCompositeWrappers(t *testing.T) {
	typedFn := func(_ context.Context, _ *gitlabclient.Client, _ testInput) (testOutput, error) {
		return testOutput{}, nil
	}
	voidFn := func(_ context.Context, _ *gitlabclient.Client, _ testInput) error {
		return nil
	}

	tests := []struct {
		name                string
		routes              ActionMap
		wantDestructiveHint bool
	}{
		{
			name: "AllNonDestructive",
			routes: ActionMap{
				"list":   RouteAction(nil, typedFn),
				"get":    RouteAction(nil, typedFn),
				"create": RouteAction(nil, typedFn),
			},
			wantDestructiveHint: false,
		},
		{
			name: "OneDestructiveAction",
			routes: ActionMap{
				"list":   RouteAction(nil, typedFn),
				"get":    RouteAction(nil, typedFn),
				"delete": DestructiveVoidAction(nil, voidFn),
			},
			wantDestructiveHint: true,
		},
		{
			name: "MultipleDestructiveActions",
			routes: ActionMap{
				"list":   RouteAction(nil, typedFn),
				"delete": DestructiveVoidAction(nil, voidFn),
				"remove": DestructiveVoidAction(nil, voidFn),
				"revoke": DestructiveAction(nil, typedFn),
			},
			wantDestructiveHint: true,
		},
		{
			name: "OnlyDestructiveActions",
			routes: ActionMap{
				"delete": DestructiveVoidAction(nil, voidFn),
				"purge":  DestructiveVoidAction(nil, voidFn),
			},
			wantDestructiveHint: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ann := DeriveAnnotations(tt.routes)
			got := ann.DestructiveHint != nil && *ann.DestructiveHint
			if got != tt.wantDestructiveHint {
				t.Errorf("DestructiveHint = %v, want %v", got, tt.wantDestructiveHint)
			}
		})
	}
}

// TestMakeMetaHandler_CompositeWrapperConfirmation verifies that MakeMetaHandler
// correctly triggers (or skips) confirmation for routes built with composite
// wrappers, covering representative domain action patterns.
func TestMakeMetaHandler_CompositeWrapperConfirmation(t *testing.T) {
	var typedCalls, voidCalls int
	typedFn := func(_ context.Context, _ *gitlabclient.Client, _ testInput) (testOutput, error) {
		typedCalls++
		return testOutput{Result: "ok"}, nil
	}
	voidFn := func(_ context.Context, _ *gitlabclient.Client, _ testInput) error {
		voidCalls++
		return nil
	}

	routes := ActionMap{
		"list":   RouteAction(nil, typedFn),
		"get":    RouteAction(nil, typedFn),
		"create": RouteAction(nil, typedFn),
		"update": RouteAction(nil, typedFn),
		"delete": DestructiveVoidAction(nil, voidFn),
		"remove": DestructiveAction(nil, typedFn),
	}

	formatter := func(result any) *mcp.CallToolResult {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "ok"}},
		}
	}
	handler := MakeMetaHandler("test_domain", routes, formatter)

	tests := []struct {
		name       string
		action     string
		params     map[string]any
		wantCalled bool
	}{
		{name: "list", action: "list", params: map[string]any{}, wantCalled: true},
		{name: "get", action: "get", params: map[string]any{}, wantCalled: true},
		{name: "create", action: "create", params: map[string]any{}, wantCalled: true},
		{name: "update", action: "update", params: map[string]any{}, wantCalled: true},
		// Destructive composite wrappers without elicitation support fail
		// closed: the wrapped handler must not run and the result must
		// instruct re-sending with confirm=true.
		{name: "delete_blocked", action: "delete", params: map[string]any{}, wantCalled: false},
		{name: "remove_blocked", action: "remove", params: map[string]any{}, wantCalled: false},
		// Explicit confirm=true bypasses the guard for both wrapper kinds.
		{name: "delete_confirm", action: "delete", params: map[string]any{"confirm": true}, wantCalled: true},
		{name: "remove_confirm", action: "remove", params: map[string]any{"confirm": true}, wantCalled: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			callsBefore := typedCalls + voidCalls
			input := MetaToolInput{
				Action: tt.action,
				Params: tt.params,
			}

			req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "test_domain"}}

			result, _, err := handler(context.Background(), req, input)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result == nil {
				t.Fatal("expected result but got nil")
			}
			called := typedCalls+voidCalls > callsBefore
			if called != tt.wantCalled {
				t.Fatalf("handler called = %v, want %v", called, tt.wantCalled)
			}
			if !tt.wantCalled {
				if !result.IsError {
					t.Errorf("blocked result.IsError = false, want true")
				}
				tc, ok := result.Content[0].(*mcp.TextContent)
				if !ok || !strings.Contains(tc.Text, "confirm=true") {
					t.Errorf("blocked result content = %+v, want confirm=true instruction", result.Content[0])
				}
			}
		})
	}
}

// --- OutputSchema tests (TASK-064/065/066/067/071) ---

// TestRouteAction_OutputSchema verifies RouteAction populates OutputSchema
// from the result type R.
func TestRouteAction_OutputSchema(t *testing.T) {
	client := &gitlabclient.Client{}
	route := RouteAction(client, func(_ context.Context, _ *gitlabclient.Client, _ testInput) (testOutput, error) {
		return testOutput{}, nil
	})
	if route.OutputSchema == nil {
		t.Fatal("expected OutputSchema to be non-nil for RouteAction[T,R]")
	}
	typ, ok := route.OutputSchema["type"]
	if !ok || typ != "object" {
		t.Errorf("expected OutputSchema type=object, got %v", typ)
	}
	props, propsOK := route.OutputSchema["properties"].(map[string]any)
	if !propsOK {
		t.Fatal("expected OutputSchema to have properties")
	}
	if _, hasResult := props["result"]; !hasResult {
		t.Error("expected OutputSchema to include 'result' property from testOutput struct")
	}
}

// TestDestructiveAction_OutputSchema verifies DestructiveAction populates OutputSchema.
func TestDestructiveAction_OutputSchema(t *testing.T) {
	client := &gitlabclient.Client{}
	route := DestructiveAction(client, func(_ context.Context, _ *gitlabclient.Client, _ testInput) (testOutput, error) {
		return testOutput{}, nil
	})
	if route.OutputSchema == nil {
		t.Fatal("expected OutputSchema to be non-nil for DestructiveAction[T,R]")
	}
	if !route.Destructive {
		t.Error("expected Destructive=true")
	}
}

// TestRouteActionWithRequest_OutputSchema verifies RouteActionWithRequest populates OutputSchema.
func TestRouteActionWithRequest_OutputSchema(t *testing.T) {
	client := &gitlabclient.Client{}
	route := RouteActionWithRequest(client, func(_ context.Context, _ *mcp.CallToolRequest, _ *gitlabclient.Client, _ testInput) (testOutput, error) {
		return testOutput{}, nil
	})
	if route.OutputSchema == nil {
		t.Fatal("expected OutputSchema to be non-nil for RouteActionWithRequest[T,R]")
	}
}

// TestDestructiveActionWithRequest_OutputSchema verifies DestructiveActionWithRequest populates OutputSchema.
func TestDestructiveActionWithRequest_OutputSchema(t *testing.T) {
	client := &gitlabclient.Client{}
	route := DestructiveActionWithRequest(client, func(_ context.Context, _ *mcp.CallToolRequest, _ *gitlabclient.Client, _ testInput) (testOutput, error) {
		return testOutput{}, nil
	})
	if route.OutputSchema == nil {
		t.Fatal("expected OutputSchema to be non-nil")
	}
	if !route.Destructive {
		t.Error("expected Destructive=true")
	}
}

// TestRouteVoidAction_OutputSchema verifies void variants expose typed output schemas.
func TestRouteVoidAction_OutputSchema(t *testing.T) {
	client := &gitlabclient.Client{}
	route := RouteVoidAction(client, func(_ context.Context, _ *gitlabclient.Client, _ testInput) error {
		return nil
	})
	if route.OutputSchema == nil {
		t.Fatal("expected OutputSchema to be non-nil for void action")
	}
}

// TestDestructiveVoidAction_OutputSchema verifies destructive void variants expose typed output schemas.
func TestDestructiveVoidAction_OutputSchema(t *testing.T) {
	client := &gitlabclient.Client{}
	route := DestructiveVoidAction(client, func(_ context.Context, _ *gitlabclient.Client, _ testInput) error {
		return nil
	})
	if route.OutputSchema == nil {
		t.Fatal("expected OutputSchema to be non-nil for destructive void action")
	}
	if !route.Destructive {
		t.Error("expected Destructive=true")
	}
}

// TestSchemaForRoute_Caching verifies that SchemaForRoute returns the same
// map instance across multiple calls (cache hit).
func TestSchemaForRoute_Caching(t *testing.T) {
	s1 := SchemaForRoute[testOutput]()
	s2 := SchemaForRoute[testOutput]()
	if s1 == nil {
		t.Fatal("expected non-nil schema")
	}
	if s2 == nil {
		t.Fatal("expected non-nil schema on second call")
	}
	j1, err := json.Marshal(s1)
	if err != nil {
		t.Fatalf("marshal s1: %v", err)
	}
	j2, err := json.Marshal(s2)
	if err != nil {
		t.Fatalf("marshal s2: %v", err)
	}
	if string(j1) != string(j2) {
		t.Errorf("cached schemas differ:\n%s\n%s", j1, j2)
	}
}

// TestMetaToolOutputSchema_IsEnvelope verifies the envelope schema returned
// by MetaToolOutputSchema() contains cross-cutting fields and does NOT contain
// per-action schemas (regression test for TASK-067).
func TestMetaToolOutputSchema_IsEnvelope(t *testing.T) {
	schema := MetaToolOutputSchema()
	if schema["type"] != "object" {
		t.Errorf("expected type=object, got %v", schema["type"])
	}
	addProps, hasAddProps := schema["additionalProperties"]
	if !hasAddProps || addProps != true {
		t.Error("envelope schema must have additionalProperties=true")
	}
	props, propsOK := schema["properties"].(map[string]any)
	if !propsOK {
		t.Fatal("expected properties map")
	}
	if _, hasNextSteps := props["next_steps"]; !hasNextSteps {
		t.Error("expected next_steps in envelope properties")
	}
	if _, hasPagination := props["pagination"]; !hasPagination {
		t.Error("expected pagination in envelope properties")
	}
	// Envelope must NOT contain per-action output schemas.
	if _, hasResult := props["result"]; hasResult {
		t.Error("envelope should not contain per-action fields like 'result'")
	}
}

// dispatchPaginationSchema returns the pagination object the action-dispatch
// envelope declares, failing the test when the envelope carries none.
func dispatchPaginationSchema(t *testing.T) map[string]any {
	t.Helper()
	props, ok := ActionDispatchOutputSchema()["properties"].(map[string]any)
	if !ok {
		t.Fatal("envelope declares no properties")
	}
	pagination, ok := props["pagination"].(map[string]any)
	if !ok {
		t.Fatal("envelope declares no pagination object")
	}
	return pagination
}

// structFieldJSONName returns the JSON name of the named field of typ, read
// from its tag the way encoding/json reads it.
func structFieldJSONName(t *testing.T, typ reflect.Type, field string) string {
	t.Helper()
	f, ok := typ.FieldByName(field)
	if !ok {
		t.Fatalf("%s has no field %s", typ, field)
	}
	return jsonFieldName(f)
}

// TestActionDispatchOutputSchema_PaginationProperties_MatchPaginationOutputTags
// holds the pagination properties of the envelope the meta tools and
// gitlab_execute_action declare to the JSON names and kinds of
// [PaginationOutput], which is the block every list read over REST carries.
// The envelope named the total `total` while every result wrote `total_items`,
// and nothing noticed, because the envelope declares additionalProperties and
// so validates a result that carries neither: a client reading the schema was
// told to look for a field no result has (issue 1167). The properties are read
// from the struct rather than listed here, so a field added to the struct, or
// renamed in it, fails this test until the envelope says the same.
func TestActionDispatchOutputSchema_PaginationProperties_MatchPaginationOutputTags(t *testing.T) {
	props, ok := dispatchPaginationSchema(t)["properties"].(map[string]any)
	if !ok {
		t.Fatal("pagination object declares no properties")
	}
	schemaTypeOf := map[reflect.Kind]string{reflect.Int64: "integer", reflect.Bool: "boolean", reflect.String: "string"}
	typ := reflect.TypeFor[PaginationOutput]()
	want := make(map[string]string, typ.NumField())
	for f := range typ.Fields() {
		kind, known := schemaTypeOf[f.Type.Kind()]
		if !known {
			t.Fatalf("PaginationOutput.%s is a %s, which this test has no JSON Schema type for", f.Name, f.Type.Kind())
		}
		want[jsonFieldName(f)] = kind
	}
	for name, wantType := range want {
		prop, declared := props[name].(map[string]any)
		if !declared {
			t.Errorf("pagination declares no %q, which every REST list result carries", name)
			continue
		}
		if prop["type"] != wantType {
			t.Errorf("pagination.%s type = %v, want %q", name, prop["type"], wantType)
		}
		if desc, _ := prop["description"].(string); desc == "" {
			t.Errorf("pagination.%s has no description", name)
		}
	}
	for name := range props {
		if _, carried := want[name]; !carried {
			t.Errorf("pagination declares %q, which no PaginationOutput field writes", name)
		}
	}
}

// TestActionDispatchOutputSchema_PaginationDescription_NamesTheFieldsAListPagesBy
// holds the description of the envelope's pagination object to the names a
// model has to spell to read the next page, each read from the type that
// carries it: a REST list's has_more and next_page and the page input
// next_page feeds, and a GraphQL list's has_next_page and end_cursor and the
// after input the cursor feeds. A list read over GraphQL carries its cursor
// block under the same pagination key, and a description naming only the REST
// fields sent a model reading one to look for fields it does not have.
func TestActionDispatchOutputSchema_PaginationDescription_NamesTheFieldsAListPagesBy(t *testing.T) {
	desc, _ := dispatchPaginationSchema(t)["description"].(string)
	cases := []struct {
		name  string
		typ   reflect.Type
		field string
	}{
		{name: "REST has_more", typ: reflect.TypeFor[PaginationOutput](), field: "HasMore"},
		{name: "REST next_page", typ: reflect.TypeFor[PaginationOutput](), field: "NextPage"},
		{name: "REST page input", typ: reflect.TypeFor[PaginationInput](), field: "Page"},
		{name: "REST keyset next_page_token", typ: reflect.TypeFor[PaginationOutput](), field: "NextPageToken"},
		{name: "REST keyset page_token input", typ: reflect.TypeFor[KeysetPaginationInput](), field: "PageToken"},
		{name: "GraphQL has_next_page", typ: reflect.TypeFor[GraphQLForwardPaginationOutput](), field: "HasNextPage"},
		{name: "GraphQL end_cursor", typ: reflect.TypeFor[GraphQLForwardPaginationOutput](), field: "EndCursor"},
		{name: "GraphQL after input", typ: reflect.TypeFor[GraphQLPaginationInput](), field: "After"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name := structFieldJSONName(t, tc.typ, tc.field)
			if !strings.Contains(desc, "`"+name+"`") {
				t.Errorf("pagination description does not name `%s`:\n%s", name, desc)
			}
		})
	}
}

// TestRoute_OutputSchema_Nil verifies plain Route() has nil OutputSchema.
func TestRoute_OutputSchema_Nil(t *testing.T) {
	r := Route(func(_ context.Context, _ map[string]any) (any, error) {
		return "", nil
	})
	if r.OutputSchema != nil {
		t.Error("expected nil OutputSchema for plain Route()")
	}
}

// TestDestructiveRoute_OutputSchema_Nil verifies plain DestructiveRoute() has nil OutputSchema.
func TestDestructiveRoute_OutputSchema_Nil(t *testing.T) {
	r := DestructiveRoute(func(_ context.Context, _ map[string]any) (any, error) {
		return "", nil
	})
	if r.OutputSchema != nil {
		t.Error("expected nil OutputSchema for plain DestructiveRoute()")
	}
}

// --- Coverage tests for BuildMetaToolSchema helpers and supporting paths ---
// The following tests target branches not exercised by the higher-level
// tests above:
//
//   - SetMetaParamSchemaMode: package-level mode setter.
//   - resolveTopLevelRef: every fallback branch when $ref / $defs are
//     missing or malformed.
//   - compactParamsSchema: nil input, missing/non-object properties,
//     non-map property entries, and $ref resolution.
//   - buildMetaActionDefinitions: per-action InputSchema = nil fallback.
//   - schemaForType: pointer dereference and cache hit paths.
//   - stripReservedKeys: presence of reserved keys mixed with real fields
//     (covers the "out[k] = v" copy branch).
//   - UnmarshalParams: double-failure path preserves the original error.
//   - FinishToolResult: the hint scan iterating past non-text content.

// TestSetMetaParamSchemaMode_ValidValues verifies that each documented mode
// is accepted and round-trips through currentMetaParamSchemaMode.
func TestSetMetaParamSchemaMode_ValidValues(t *testing.T) {
	t.Cleanup(func() { SetMetaParamSchemaMode(MetaParamSchemaOpaque) })

	for _, mode := range []string{MetaParamSchemaOpaque, MetaParamSchemaCompact, MetaParamSchemaFull} {
		t.Run(mode, func(t *testing.T) {
			SetMetaParamSchemaMode(mode)
			if got := currentMetaParamSchemaMode(); got != mode {
				t.Errorf("currentMetaParamSchemaMode() = %q, want %q", got, mode)
			}
		})
	}
}

// TestSetMetaParamSchemaMode_InvalidCoercesToOpaque verifies that an unknown
// mode is silently coerced to "opaque" so misconfiguration cannot break the
// tools/list payload.
func TestSetMetaParamSchemaMode_InvalidCoercesToOpaque(t *testing.T) {
	t.Cleanup(func() { SetMetaParamSchemaMode(MetaParamSchemaOpaque) })

	SetMetaParamSchemaMode(MetaParamSchemaFull)
	SetMetaParamSchemaMode("nonsense")
	if got := currentMetaParamSchemaMode(); got != MetaParamSchemaOpaque {
		t.Errorf("invalid mode should coerce to opaque, got %q", got)
	}
}

// TestSetMetaParamSchemaModeScoped_RestoresPreviousMode verifies scoped mode
// overrides restore the prior global setting.
func TestSetMetaParamSchemaModeScoped_RestoresPreviousMode(t *testing.T) {
	SetMetaParamSchemaMode(MetaParamSchemaCompact)
	t.Cleanup(func() { SetMetaParamSchemaMode(MetaParamSchemaOpaque) })

	restore := SetMetaParamSchemaModeScoped(MetaParamSchemaFull)
	if got := currentMetaParamSchemaMode(); got != MetaParamSchemaFull {
		t.Fatalf("currentMetaParamSchemaMode() = %q, want %q", got, MetaParamSchemaFull)
	}
	restore()
	if got := currentMetaParamSchemaMode(); got != MetaParamSchemaCompact {
		t.Fatalf("restored mode = %q, want %q", got, MetaParamSchemaCompact)
	}
}

// TestResolveTopLevelRef_NoRef returns the schema unchanged when no
// top-level $ref is present.
func TestResolveTopLevelRef_NoRef(t *testing.T) {
	s := map[string]any{"type": "object"}
	got := resolveTopLevelRef(s)
	if !reflect.DeepEqual(got, s) {
		t.Errorf("expected schema returned unchanged, got %v", got)
	}
}

// TestResolveTopLevelRef_RefWithoutDefs returns the schema unchanged when
// $defs is absent; we cannot resolve the reference so the original wins.
func TestResolveTopLevelRef_RefWithoutDefs(t *testing.T) {
	s := map[string]any{"$ref": "#/$defs/Foo"}
	got := resolveTopLevelRef(s)
	if !reflect.DeepEqual(got, s) {
		t.Errorf("expected schema returned unchanged, got %v", got)
	}
}

// TestResolveTopLevelRef_RefWrongPrefix returns the schema unchanged when
// the $ref does not match the supported "#/$defs/" prefix.
func TestResolveTopLevelRef_RefWrongPrefix(t *testing.T) {
	s := map[string]any{
		"$ref":  "https://example.com/schema.json",
		"$defs": map[string]any{"Foo": map[string]any{"type": "object"}},
	}
	got := resolveTopLevelRef(s)
	if !reflect.DeepEqual(got, s) {
		t.Errorf("non-internal $ref should be returned unchanged, got %v", got)
	}
}

// TestResolveTopLevelRef_RefMissingTarget returns the schema unchanged when
// the referenced $defs entry does not exist.
func TestResolveTopLevelRef_RefMissingTarget(t *testing.T) {
	s := map[string]any{
		"$ref":  "#/$defs/Missing",
		"$defs": map[string]any{"Other": map[string]any{"type": "object"}},
	}
	got := resolveTopLevelRef(s)
	if !reflect.DeepEqual(got, s) {
		t.Errorf("missing target should return original schema, got %v", got)
	}
}

// TestResolveTopLevelRef_ResolvesValidRef returns the referenced $defs
// entry when the reference is well-formed.
func TestResolveTopLevelRef_ResolvesValidRef(t *testing.T) {
	target := map[string]any{
		"type":       "object",
		"properties": map[string]any{"id": map[string]any{"type": "integer"}},
	}
	s := map[string]any{
		"$ref":  "#/$defs/Foo",
		"$defs": map[string]any{"Foo": target},
	}
	got := resolveTopLevelRef(s)
	if !reflect.DeepEqual(got, target) {
		t.Errorf("expected ref to resolve to target, got %v", got)
	}
}

// TestCompactParamsSchema_Nil returns nil for a nil schema.
func TestCompactParamsSchema_Nil(t *testing.T) {
	if got := compactParamsSchema(nil); got != nil {
		t.Errorf("expected nil, got %v", got)
	}
}

// TestCompactParamsSchema_NoProperties returns a permissive open object
// schema when the input has no `properties` field.
func TestCompactParamsSchema_NoProperties(t *testing.T) {
	got := compactParamsSchema(map[string]any{"type": "object"})
	if got["type"] != "object" {
		t.Errorf("type = %v, want object", got["type"])
	}
	if got["additionalProperties"] != true {
		t.Errorf("additionalProperties = %v, want true", got["additionalProperties"])
	}
	if _, hasProps := got["properties"]; hasProps {
		t.Errorf("expected no properties field, got %v", got["properties"])
	}
}

// TestCompactParamsSchema_NonObjectProperty replaces non-map property values
// (e.g. arrays, scalars) with empty schemas rather than panicking.
func TestCompactParamsSchema_NonObjectProperty(t *testing.T) {
	got := compactParamsSchema(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"weird": "not-a-map",
			"id":    map[string]any{"type": "integer"},
		},
	})
	props, _ := got["properties"].(map[string]any)
	weird, _ := props["weird"].(map[string]any)
	if weird == nil {
		t.Fatalf("expected empty map for non-object property, got %v", props["weird"])
	}
	if len(weird) != 0 {
		t.Errorf("expected empty schema for non-object property, got %v", weird)
	}
	id, _ := props["id"].(map[string]any)
	if id["type"] != "integer" {
		t.Errorf("id type = %v, want integer", id["type"])
	}
}

// TestCompactParamsSchema_PropertyWithEnum keeps only type and enum fields
// per property; description and other metadata are dropped.
func TestCompactParamsSchema_PropertyWithEnum(t *testing.T) {
	got := compactParamsSchema(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"state": map[string]any{
				"type":        "string",
				"enum":        []any{"open", "closed"},
				"description": "should be stripped",
			},
		},
	})
	props, _ := got["properties"].(map[string]any)
	state, _ := props["state"].(map[string]any)
	if state["type"] != "string" {
		t.Errorf("type = %v, want string", state["type"])
	}
	enum, ok := state["enum"].([]any)
	if !ok || len(enum) != 2 {
		t.Errorf("enum = %v, want [open closed]", state["enum"])
	}
	if _, has := state["description"]; has {
		t.Errorf("expected description to be stripped, got %v", state["description"])
	}
}

// TestCompactParamsSchema_ListWithAnEnum_KeepsItOnItsElements verifies that a
// list closed to a set keeps the set where it sits, on its elements: as the
// enum for strings, as a description that names the values for the integers no
// client may be served an enum of, and nothing at all for a list that states
// none, whose elements the compact schema leaves out as before.
func TestCompactParamsSchema_ListWithAnEnum_KeepsItOnItsElements(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items map[string]any
		want  any
	}{
		{
			name:  "strings",
			items: map[string]any{"type": "string", "enum": []any{"api", "read_api"}, "description": "should be stripped"},
			want:  map[string]any{"type": "string", "enum": []any{"api", "read_api"}},
		},
		{
			name:  "integers",
			items: map[string]any{"type": "integer", "enum": []any{10, 20}},
			want:  map[string]any{"type": "integer", "description": "One of: 10, 20."},
		},
		{name: "no enum", items: map[string]any{"type": "string"}, want: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := compactParamsSchema(map[string]any{
				"type":       "object",
				"properties": map[string]any{"values": map[string]any{"type": "array", "items": tc.items}},
			})
			entry, _ := got["properties"].(map[string]any)["values"].(map[string]any)
			if entry["type"] != "array" || !reflect.DeepEqual(entry["items"], tc.want) {
				t.Errorf("values = %#v, want an array of %#v", entry, tc.want)
			}
		})
	}
}

// TestCompactParamsSchema_ObjectProperty_KeepsItsKeysAccepted asserts that
// the compact entry of an object-typed property says which keys it accepts,
// and that the schema lockdown leaves that answer alone: a map stays open and
// keeps a simple value type, a struct whose properties the entry drops stays
// open, and only an object the full schema closes without naming a key stays
// closed. Before, every one of them reached the lockdown without
// additionalProperties and was closed with no properties, so the compact
// schema refused every key a caller could send.
func TestCompactParamsSchema_ObjectProperty_KeepsItsKeysAccepted(t *testing.T) {
	cases := []struct {
		name string
		prop map[string]any
		want any
	}{
		{name: "open map", prop: map[string]any{"type": "object", "additionalProperties": true, "properties": map[string]any{}}, want: true},
		{name: "map of strings", prop: map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string", "description": "x"}}, want: map[string]any{"type": "string"}},
		{name: "map of alternatives", prop: map[string]any{"type": "object", "additionalProperties": map[string]any{"oneOf": []any{map[string]any{"type": "string"}}}}, want: true},
		{
			name: "closed struct with properties",
			prop: map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{"url": map[string]any{"type": "string"}}},
			want: true,
		},
		{name: "closed with no keys", prop: map[string]any{"type": "object", "additionalProperties": false}, want: false},
		{name: "nothing declared", prop: map[string]any{"type": "object"}, want: true},
		{name: "nullable object", prop: map[string]any{"type": []any{"null", "object"}}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := compactParamsSchema(map[string]any{"type": "object", "properties": map[string]any{"p": tc.prop}})
			lockdownSchemaNode(got)
			entry, _ := got["properties"].(map[string]any)["p"].(map[string]any)
			if !reflect.DeepEqual(entry["additionalProperties"], tc.want) {
				t.Errorf("additionalProperties = %#v after lockdown, want %#v", entry["additionalProperties"], tc.want)
			}
		})
	}
	t.Run("scalar", func(t *testing.T) {
		got := compactParamsSchema(map[string]any{"type": "object", "properties": map[string]any{"p": map[string]any{"type": "string"}}})
		entry, _ := got["properties"].(map[string]any)["p"].(map[string]any)
		if _, has := entry["additionalProperties"]; has {
			t.Errorf("a string property carries additionalProperties: %v", entry)
		}
	})
}

// TestCompactParamsSchema_ResolvesTopLevelRef inlines a $ref before
// compacting so the final schema reflects the referenced definition.
func TestCompactParamsSchema_ResolvesTopLevelRef(t *testing.T) {
	s := map[string]any{
		"$ref": "#/$defs/Foo",
		"$defs": map[string]any{
			"Foo": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{"type": "integer", "description": "x"},
				},
			},
		},
	}
	got := compactParamsSchema(s)
	props, _ := got["properties"].(map[string]any)
	id, _ := props["id"].(map[string]any)
	if id["type"] != "integer" {
		t.Errorf("expected $ref to resolve before compacting, got %v", got)
	}
	if _, has := got["$defs"]; has {
		t.Error("expected $defs to be dropped from compacted schema")
	}
}

// TestBuildMetaActionDefinitions_NilInputSchemaFallsBackToOpenObject
// substitutes a permissive object schema when a route does not declare an
// InputSchema.
func TestBuildMetaActionDefinitions_NilInputSchemaFallsBackToOpenObject(t *testing.T) {
	routes := ActionMap{
		"act": {Handler: func(_ context.Context, _ map[string]any) (any, error) {
			return struct{}{}, nil
		}},
	}
	definitions := buildMetaActionDefinitions(routes, []string{"act"}, false)
	if len(definitions) != 1 {
		t.Fatalf("len(definitions) = %d, want 1", len(definitions))
	}
	params := metaDefinition(t, map[string]any{"$defs": definitions}, "act")
	if params["type"] != "object" {
		t.Errorf("nil InputSchema should fall back to type:object, got %v", params)
	}
	if params["additionalProperties"] != true {
		t.Errorf("nil InputSchema should set additionalProperties:true, got %v", params)
	}
}

// TestSchemaForType_PointerType dereferences pointer types so *T and T
// produce the same cached schema.
func TestSchemaForType_PointerType(t *testing.T) {
	type sample struct {
		Name string `json:"name"`
	}
	direct := schemaForType(reflect.TypeFor[sample]())
	pointer := schemaForType(reflect.TypeFor[*sample]())
	if direct == nil || pointer == nil {
		t.Fatal("expected non-nil schemas for both T and *T")
	}
	if !reflect.DeepEqual(direct, pointer) {
		t.Errorf("schemaForType(T) and schemaForType(*T) should be equal,\n  T  = %v\n  *T = %v", direct, pointer)
	}
}

// TestSchemaForType_CacheHit returns the cached schema for repeated calls
// with the same reflect.Type.
func TestSchemaForType_CacheHit(t *testing.T) {
	type cached struct {
		ID int `json:"id"`
	}
	first := schemaForType(reflect.TypeFor[cached]())
	second := schemaForType(reflect.TypeFor[cached]())
	if first == nil || second == nil {
		t.Fatal("expected non-nil schemas")
	}
	// Cache hit should return the same map pointer.
	if reflect.ValueOf(first).Pointer() != reflect.ValueOf(second).Pointer() {
		t.Error("expected cached schema map to be reused on second call")
	}
}

// TestBuildSchemaForType_ARoundTripThatFails_PublishesNoSchema verifies a
// schema that would not marshal, and bytes that would not decode, each leave
// the type with no schema rather than a half-built one. A schema jsonschema-go
// reflected from a Go type always does both, so the seams stand in for a
// library that stopped doing so; the call is made on buildSchemaForType rather
// than through the process-wide cache, which would keep the failure for every
// later test. Not parallel: the seams are the package's.
func TestBuildSchemaForType_ARoundTripThatFails_PublishesNoSchema(t *testing.T) {
	type sample struct {
		Name string `json:"name"`
	}
	if buildSchemaForType(reflect.TypeFor[sample]()) == nil {
		t.Fatal("buildSchemaForType() = nil before any seam was replaced, want a schema")
	}
	refused := errors.New("refused")
	t.Run("the marshal", func(t *testing.T) {
		replaceForTest(t, &schemaToJSON, func(any) ([]byte, error) { return nil, refused })
		if got := buildSchemaForType(reflect.TypeFor[sample]()); got != nil {
			t.Errorf("buildSchemaForType() = %v, want nil", got)
		}
	})
	t.Run("the unmarshal", func(t *testing.T) {
		replaceForTest(t, &schemaFromJSON, func([]byte, any) error { return refused })
		if got := buildSchemaForType(reflect.TypeFor[sample]()); got != nil {
			t.Errorf("buildSchemaForType() = %v, want nil", got)
		}
	})
}

// TestInputSchemaForType_RequiredSuffixRemoved verifies requiredness is kept in
// the schema's required array instead of leaking into property descriptions.
func TestInputSchemaForType_RequiredSuffixRemoved(t *testing.T) {
	type requiredDescription struct {
		Name string `json:"name" jsonschema:"Resource name,required"`
	}

	schema := inputSchemaForType(reflect.TypeFor[requiredDescription]())
	properties := schema["properties"].(map[string]any)
	name := properties["name"].(map[string]any)
	if name["description"] != "Resource name" {
		t.Fatalf("description = %q, want Resource name", name["description"])
	}
	required := schema["required"].([]string)
	if !reflect.DeepEqual(required, []string{"name"}) {
		t.Fatalf("required = %v, want [name]", required)
	}
}

// TestJSONSchemaTags_InternalTools_PutRequiredLast holds every jsonschema tag
// under internal/tools to the one order this package reads: the description
// first and the required marker last. jsonschema-go takes the whole tag as the
// property's description, and inputSchemaForType trims only a trailing
// ",required" from it, so a tag written "required,Description" keeps its field
// required (jsonSchemaTagHasRequired splits the tag on commas) while every
// surface serves "required," at the head of the description (issue 1355).
// Nothing else reads the order, so this is what stops a new tag being written
// that way.
func TestJSONSchemaTags_InternalTools_PutRequiredLast(t *testing.T) {
	misplaced, err := jsonSchemaTagsWithRequiredNotLast(filepath.Join(findRepoRoot(t), "internal", "tools"))
	if err != nil {
		t.Fatalf("read internal/tools: %v", err)
	}
	if len(misplaced) > 0 {
		t.Errorf("%d jsonschema tag(s) put required before the description, which is then served beginning \"required,\"; write it last:\n  %s",
			len(misplaced), strings.Join(misplaced, "\n  "))
	}
}

// TestJSONSchemaTagsWithRequiredNotLast_PlantedTree_FindsOnlyTheMisplacedTag
// drives the sweep over a tree it plants, so the guardrail above cannot pass
// for having read nothing: a required marker ahead of the description is
// reported with its file and line; one at the end, a description that merely
// contains the word, a tag with no marker and a struct tag carrying no
// jsonschema key are not; and a nested checkout, which on a machine running
// the parallel-agent tooling is another branch's copy of this tree, is not
// read at all.
func TestJSONSchemaTagsWithRequiredNotLast_PlantedTree_FindsOnlyTheMisplacedTag(t *testing.T) {
	dir := t.TempDir()
	plant := func(rel, src string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	plant("domain/input.go", "package domain\n\n"+
		"type Input struct {\n"+
		"\tFirst  string `json:\"first\" jsonschema:\"required,Group full path\"`\n"+
		"\tLast   string `json:\"last\" jsonschema:\"Group full path,required\"`\n"+
		"\tWord   string `json:\"word\" jsonschema:\"Path, required for a subgroup\"`\n"+
		"\tNone   string `json:\"none\" jsonschema:\"Optional path\"`\n"+
		"\tNoKey  string `json:\"no_key\"`\n"+
		"\tNoTag  string\n"+
		"}\n")
	plant("worktree/.git", "gitdir: elsewhere\n")
	plant("worktree/input.go", "package worktree\n\n"+
		"type Input struct {\n"+
		"\tFirst string `json:\"first\" jsonschema:\"required,Another branch\"`\n"+
		"}\n")

	misplaced, err := jsonSchemaTagsWithRequiredNotLast(dir)
	if err != nil {
		t.Fatalf("jsonSchemaTagsWithRequiredNotLast() error = %v", err)
	}
	want := []string{"domain/input.go:4: required,Group full path"}
	if !reflect.DeepEqual(misplaced, want) {
		t.Errorf("jsonSchemaTagsWithRequiredNotLast() = %q, want %q", misplaced, want)
	}
}

// TestJSONSchemaTagsWithRequiredNotLast_Unreadable_ReportsTheFailure holds the
// two ways the sweep can fail to an error rather than to an empty, passing
// list: a root it cannot open and a file that does not parse.
func TestJSONSchemaTagsWithRequiredNotLast_Unreadable_ReportsTheFailure(t *testing.T) {
	t.Run("missing root", func(t *testing.T) {
		if _, err := jsonSchemaTagsWithRequiredNotLast(filepath.Join(t.TempDir(), "absent")); err == nil {
			t.Error("jsonSchemaTagsWithRequiredNotLast(absent) error = nil, want one")
		}
	})
	t.Run("unparsable file", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "broken.go"), []byte("package broken\n\ntype {"), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		if _, err := jsonSchemaTagsWithRequiredNotLast(dir); err == nil {
			t.Error("jsonSchemaTagsWithRequiredNotLast(broken) error = nil, want one")
		}
	})
}

// jsonSchemaTagsWithRequiredNotLast parses every Go file below dir and returns,
// as "path:line: tag" relative to dir, each struct field whose jsonschema tag
// carries a required element anywhere but last. Test files are read too,
// since a fixture written that way teaches the order to whoever copies it.
// The walk is scoped to dir with os.OpenRoot and prunes what sourcewalk says
// is not this repository's source.
func jsonSchemaTagsWithRequiredNotLast(dir string) ([]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	rootFS := root.FS()
	fset := token.NewFileSet()
	var misplaced []string
	walkErr := fs.WalkDir(rootFS, ".", func(rel string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if sourcewalk.SkipDirBelowRootFS(rootFS, rel) {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") {
			return nil
		}
		src, err := fs.ReadFile(rootFS, rel)
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			field, ok := node.(*ast.Field)
			if !ok || field.Tag == nil {
				return true
			}
			tag, unquoteErr := strconv.Unquote(field.Tag.Value)
			if unquoteErr != nil {
				return true
			}
			value, found := reflect.StructTag(tag).Lookup("jsonschema")
			if found && requiredNotLast(value) {
				misplaced = append(misplaced, fmt.Sprintf("%s:%d: %s", rel, fset.Position(field.Pos()).Line, value))
			}
			return true
		})
		return nil
	})
	return misplaced, walkErr
}

// requiredNotLast reports whether a jsonschema tag value carries a required
// element before its last one.
func requiredNotLast(value string) bool {
	parts := strings.Split(value, ",")
	for _, part := range parts[:len(parts)-1] {
		if strings.TrimSpace(part) == "required" {
			return true
		}
	}
	return false
}

// TestInputSchemaForType_SecretFieldsWriteOnly verifies the fields an input
// type tags secret are marked write-only, promoted embeds included, without
// relying on jsonschema-go tag support, and that a field merely named like a
// secret is not: the tag decides, and the gate in internal/tools holds every
// secret-named field to carrying it.
func TestInputSchemaForType_SecretFieldsWriteOnly(t *testing.T) {
	type embeddedSecret struct {
		SigningToken string `json:"signing_token,omitempty" jsonschema:"Signing token" secret:"true"`
	}
	type secretInput struct {
		embeddedSecret
		Token     string `json:"token,omitempty" jsonschema:"Secret token" secret:"true"`
		Name      string `json:"name,omitempty" jsonschema:"Name"`
		PageToken string `json:"page_token,omitempty" jsonschema:"Keyset cursor"`
	}

	schema := inputSchemaForType(reflect.TypeFor[secretInput]())
	properties := schema["properties"].(map[string]any)
	for _, key := range []string{"token", "signing_token"} {
		t.Run(key, func(t *testing.T) {
			property := properties[key].(map[string]any)
			if property["writeOnly"] != true {
				t.Fatalf("%s writeOnly = %v, want true", key, property["writeOnly"])
			}
		})
	}
	for _, key := range []string{"name", "page_token"} {
		t.Run(key+" untagged", func(t *testing.T) {
			property := properties[key].(map[string]any)
			if _, ok := property["writeOnly"]; ok {
				t.Fatalf("%s should not be writeOnly: %v", key, property)
			}
		})
	}
}

// TestInputSchemaForType_UnsupportedTypeReturnsNil verifies schema generation
// returns nil for input types that jsonschema cannot represent.
//
// The unsupported struct contains a channel field. The expected nil schema keeps
// callers from registering incomplete MCP input schemas for unsupported Go
// shapes.
func TestInputSchemaForType_UnsupportedTypeReturnsNil(t *testing.T) {
	type unsupportedInput struct {
		Ch chan int `json:"ch"`
	}

	if schema := inputSchemaForType(reflect.TypeFor[unsupportedInput]()); schema != nil {
		t.Fatalf("inputSchemaForType() = %v, want nil", schema)
	}
}

// TestInputSchemaForType_PointerInputCacheHit verifies pointer input schemas are
// cached and still mark secret fields write-only.
//
// The same pointer type is requested twice and should return the same cached map
// instance. The test also checks the token field metadata so cache hits do not
// bypass secret-field decoration.
func TestInputSchemaForType_PointerInputCacheHit(t *testing.T) {
	type pointerSecretInput struct {
		Token string `json:"token,omitempty" secret:"true"`
	}

	first := inputSchemaForType(reflect.TypeFor[*pointerSecretInput]())
	second := inputSchemaForType(reflect.TypeFor[*pointerSecretInput]())
	if first == nil || second == nil {
		t.Fatal("expected non-nil schemas")
	}
	if reflect.ValueOf(first).Pointer() != reflect.ValueOf(second).Pointer() {
		t.Fatal("expected cached input schema map to be reused")
	}
	properties := first["properties"].(map[string]any)
	token := properties["token"].(map[string]any)
	if token["writeOnly"] != true {
		t.Fatalf("token writeOnly = %v, want true", token["writeOnly"])
	}
}

// TestFieldTiers_ReadsTierTag verifies FieldTiers extracts the per-field
// `tier:` struct tag (keyed by JSON name, lowercased), flattens anonymous
// embeds, and returns nil when no field declares a tier.
func TestFieldTiers_ReadsTierTag(t *testing.T) {
	type embedded struct {
		Weight int `json:"weight,omitempty" tier:"Premium"`
	}
	type input struct {
		embedded
		Title  string `json:"title"`
		Health string `json:"health_status,omitempty" tier:"ultimate"`
		Hidden string `json:"-" tier:"premium"`
	}
	got := FieldTiers(reflect.TypeFor[input]())
	want := map[string]string{"weight": "premium", "health_status": "ultimate"}
	if len(got) != len(want) {
		t.Fatalf("FieldTiers = %v, want %v", got, want)
	}
	for name, tier := range want {
		t.Run(name, func(t *testing.T) {
			if got[name] != tier {
				t.Errorf("FieldTiers[%q] = %q, want %q", name, got[name], tier)
			}
		})
	}
	if _, ok := got["title"]; ok {
		t.Error("untagged field title must not appear")
	}
	if _, ok := got["-"]; ok {
		t.Error("json:\"-\" field must be skipped")
	}

	type plain struct {
		Name string `json:"name"`
	}
	if FieldTiers(reflect.TypeFor[plain]()) != nil {
		t.Error("FieldTiers should be nil when no field declares a tier")
	}
}

// TestMarkWriteOnlySecretFields_IgnoresMissingProperties verifies secret-field
// marking leaves schemas without a properties map unchanged: passing a primitive
// schema adds no writeOnly flag, preserving non-object schemas generated for unusual inputs.
func TestMarkWriteOnlySecretFields_IgnoresMissingProperties(t *testing.T) {
	schema := map[string]any{"type": "string"}
	markWriteOnlySecretFields(schema, reflect.TypeFor[string]())

	if _, ok := schema["writeOnly"]; ok {
		t.Fatalf("schema should not be marked writeOnly: %v", schema)
	}
}

// TestMarkWriteOnlySecretFields_IgnoresNonSchemaProperties verifies secret-field
// marking skips properties that are not schema maps.
//
// The token property is intentionally a string value. The helper should not
// mutate it, avoiding panics or type corruption when schema generation returns
// unexpected property metadata.
func TestMarkWriteOnlySecretFields_IgnoresNonSchemaProperties(t *testing.T) {
	type secretInput struct {
		Token string `json:"token,omitempty" secret:"true"`
	}
	schema := map[string]any{"properties": map[string]any{"token": "not-a-schema"}}
	markWriteOnlySecretFields(schema, reflect.TypeFor[secretInput]())

	properties := schema["properties"].(map[string]any)
	if properties["token"] != "not-a-schema" {
		t.Fatalf("token property mutated unexpectedly: %v", properties["token"])
	}
}

// TestSecretTree_EdgeCases verifies secret field discovery handles pointers,
// embedded structs, ignored tags, and unexported fields.
//
// The test expects no tree for a non-struct pointer and only signing_token plus
// token for the struct with an embedded pointer. Ignored and private fields must
// not be reported as secrets even when tagged.
func TestSecretTree_EdgeCases(t *testing.T) {
	type embeddedSecret struct {
		SigningToken string `json:"signing_token,omitempty" secret:"true"`
	}
	type secretInput struct {
		*embeddedSecret
		ignored string `secret:"true"`
		Ignored string `json:"-" secret:"true"`
		Token   string `json:"token,omitempty" secret:"true"`
	}

	_ = secretInput{ignored: "private"}
	if got := secretTree(reflect.TypeFor[*string]()); got != nil {
		t.Fatalf("non-struct secret tree = %#v, want nil", got)
	}
	tree := secretTree(reflect.TypeFor[secretInput]())
	if tree == nil {
		t.Fatal("secret tree = nil, want signing_token and token")
	}
	names := slices.Sorted(maps.Keys(tree.fields))
	if !reflect.DeepEqual(names, []string{"signing_token", "token"}) {
		t.Fatalf("secret fields = %v, want [signing_token token]", names)
	}
}

// TestStripReservedKeys_MultipleKeys verifies that real keys are preserved
// when reserved keys are also present (covers the "copy" branch).
func TestStripReservedKeys_MultipleKeys(t *testing.T) {
	in := map[string]any{
		"confirm": true,
		"name":    "proj",
		"id":      42,
	}
	out := stripReservedKeys(in)
	if _, has := out["confirm"]; has {
		t.Error("expected confirm to be stripped")
	}
	if out["name"] != "proj" {
		t.Errorf("name = %v, want proj", out["name"])
	}
	if out["id"] != 42 {
		t.Errorf("id = %v, want 42", out["id"])
	}
	// Original map must not be mutated.
	if _, has := in["confirm"]; !has {
		t.Error("stripReservedKeys mutated the input map")
	}
}

// TestFinishToolResult_NonTextContentSkipped verifies the hint scan iterates
// past non-text content blocks: a resource link must not panic and must not
// be inspected for hints, so a result with only one is returned unchanged.
func TestFinishToolResult_NonTextContentSkipped(t *testing.T) {
	callResult := &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.ResourceLink{URI: "gitlab://resource"},
		},
	}
	result := map[string]any{"ok": true}
	_, got := FinishToolResult(callResult, result, ActionRoute{}, nil)
	if !reflect.DeepEqual(got, result) {
		t.Errorf("expected result unchanged when no text content, got %v", got)
	}
}

// TestUnmarshalParams_DoubleFailureReturnsOriginalError confirms that when
// neither the strict pass nor the numeric-string-coerced retry succeed, the
// original error message is preserved (rather than the retry's).
func TestUnmarshalParams_DoubleFailureReturnsOriginalError(t *testing.T) {
	type strictInput struct {
		ID int `json:"id"`
	}
	// "id" cannot be coerced from a non-numeric string to int even after
	// numeric-string coercion, so both passes fail.
	_, err := UnmarshalParams[strictInput](map[string]any{"id": "not-a-number"})
	if err == nil {
		t.Fatal("expected error from double-failure path")
	}
	if !strings.Contains(err.Error(), "invalid params for this action") {
		t.Errorf("expected wrapped error message, got %q", err.Error())
	}
}

// routeSchemaTestInput defines parameters for the route schema test operation.
type routeSchemaTestInput struct {
	ID int `json:"id"`
}

// TestRouteVoidAction_ValidInput_ReturnsTypedOutput verifies that a void route
// returns a typed success output for valid input.
func TestRouteVoidAction_ValidInput_ReturnsTypedOutput(t *testing.T) {
	t.Parallel()

	route := RouteVoidAction((*gitlabclient.Client)(nil), func(_ context.Context, _ *gitlabclient.Client, input routeSchemaTestInput) error {
		if input.ID != 7 {
			t.Fatalf("input.ID = %d, want 7", input.ID)
		}
		return nil
	})

	if route.OutputSchema == nil {
		t.Fatal("RouteVoidAction OutputSchema is nil")
	}
	if route.Destructive {
		t.Fatal("RouteVoidAction marked route destructive")
	}

	result, err := route.Handler(context.Background(), map[string]any{"id": 7})
	if err != nil {
		t.Fatalf("route handler returned error: %v", err)
	}
	out, ok := result.(VoidOutput)
	if !ok {
		t.Fatalf("route handler result type = %T, want VoidOutput", result)
	}
	if out.Status != "success" {
		t.Fatalf("VoidOutput.Status = %q, want success", out.Status)
	}
	if out.Message == "" {
		t.Fatal("VoidOutput.Message is empty")
	}
}

// TestRouteVoidAction_InvalidInput_ReturnsError verifies that invalid input is
// rejected before the wrapped void handler runs.
func TestRouteVoidAction_InvalidInput_ReturnsError(t *testing.T) {
	t.Parallel()

	route := RouteVoidAction((*gitlabclient.Client)(nil), func(context.Context, *gitlabclient.Client, routeSchemaTestInput) error {
		t.Fatal("handler should not be called for invalid input")
		return nil
	})

	result, err := route.Handler(context.Background(), map[string]any{"unknown": true})
	if err == nil {
		t.Fatal("route handler returned nil error for invalid input")
	}
	if result != nil {
		t.Fatalf("route handler result = %#v, want nil", result)
	}
}

// TestDestructiveVoidAction_ValidInput_ReturnsTypedOutput verifies that a
// destructive void route returns DeleteOutput and marks the route destructive.
func TestDestructiveVoidAction_ValidInput_ReturnsTypedOutput(t *testing.T) {
	t.Parallel()

	route := DestructiveVoidAction((*gitlabclient.Client)(nil), func(_ context.Context, _ *gitlabclient.Client, input routeSchemaTestInput) error {
		if input.ID != 11 {
			t.Fatalf("input.ID = %d, want 11", input.ID)
		}
		return nil
	})

	if route.OutputSchema == nil {
		t.Fatal("DestructiveVoidAction OutputSchema is nil")
	}
	if !route.Destructive {
		t.Fatal("DestructiveVoidAction did not mark route destructive")
	}

	result, err := route.Handler(context.Background(), map[string]any{"id": 11})
	if err != nil {
		t.Fatalf("route handler returned error: %v", err)
	}
	out, ok := result.(DeleteOutput)
	if !ok {
		t.Fatalf("route handler result type = %T, want DeleteOutput", result)
	}
	if out.Status != "success" {
		t.Fatalf("DeleteOutput.Status = %q, want success", out.Status)
	}
	if out.Message == "" {
		t.Fatal("DeleteOutput.Message is empty")
	}
}

// TestDestructiveVoidAction_HandlerError_PropagatesError verifies that errors
// from destructive void handlers are returned unchanged.
func TestDestructiveVoidAction_HandlerError_PropagatesError(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("delete failed")
	route := DestructiveVoidAction((*gitlabclient.Client)(nil), func(context.Context, *gitlabclient.Client, routeSchemaTestInput) error {
		return wantErr
	})

	result, err := route.Handler(context.Background(), map[string]any{"id": 1})
	if !errors.Is(err, wantErr) {
		t.Fatalf("route handler error = %v, want %v", err, wantErr)
	}
	if result != nil {
		t.Fatalf("route handler result = %#v, want nil", result)
	}
}

// TestWithVoidOutput_NilResult_ReturnsSuccessOutput verifies that nil inner
// results are replaced with the configured success output.
func TestWithVoidOutput_NilResult_ReturnsSuccessOutput(t *testing.T) {
	t.Parallel()

	sentinel := struct{ OK bool }{OK: true}
	var nilResult any
	inner := func(_ context.Context, _ map[string]any) (any, error) { return nilResult, nil }
	wrapped := withVoidOutput(inner, sentinel)

	result, err := wrapped(context.Background(), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != sentinel {
		t.Fatalf("result = %#v, want %#v", result, sentinel)
	}
}

// TestWithVoidOutput_NonNilResult_PassesThrough verifies that non-nil inner
// results are returned unchanged.
func TestWithVoidOutput_NonNilResult_PassesThrough(t *testing.T) {
	t.Parallel()

	original := struct{ Val int }{Val: 42}
	inner := func(_ context.Context, _ map[string]any) (any, error) { return original, nil }
	wrapped := withVoidOutput(inner, struct{ OK bool }{OK: true})

	result, err := wrapped(context.Background(), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != original {
		t.Fatalf("result = %#v, want %#v", result, original)
	}
}

// TestWithVoidOutput_InnerError_PropagatesError verifies that inner handler
// errors bypass success-output substitution.
func TestWithVoidOutput_InnerError_PropagatesError(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("inner failure")
	inner := func(_ context.Context, _ map[string]any) (any, error) { return nil, wantErr }
	wrapped := withVoidOutput(inner, struct{}{})

	result, err := wrapped(context.Background(), nil)
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want %v", err, wantErr)
	}
	if result != nil {
		t.Fatalf("result = %#v, want nil", result)
	}
}

// TestDestructiveVoidActionWithRequest_ValidInput_ReturnsDeleteOutput verifies
// that request-aware destructive void routes return DeleteOutput on success.
func TestDestructiveVoidActionWithRequest_ValidInput_ReturnsDeleteOutput(t *testing.T) {
	t.Parallel()

	route := DestructiveVoidActionWithRequest((*gitlabclient.Client)(nil),
		func(_ context.Context, _ *mcp.CallToolRequest, _ *gitlabclient.Client, _ routeSchemaTestInput) error {
			return nil
		})

	if !route.Destructive {
		t.Fatal("expected Destructive = true")
	}
	if route.OutputSchema == nil {
		t.Fatal("expected OutputSchema to be set")
	}
	result, err := route.Handler(context.Background(), map[string]any{"id": 1})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, ok := result.(DeleteOutput)
	if !ok {
		t.Fatalf("result type = %T, want DeleteOutput", result)
	}
	if out.Status != "success" {
		t.Fatalf("Status = %q, want \"success\"", out.Status)
	}
}

// TestMetaToolVoidActions_ProtocolCall_ReturnsStructuredContent verifies that
// protocol-level calls to void actions include typed structured content.
func TestMetaToolVoidActions_ProtocolCall_ReturnsStructuredContent(t *testing.T) {
	routes := ActionMap{
		"delete": DestructiveVoidAction((*gitlabclient.Client)(nil), func(context.Context, *gitlabclient.Client, routeSchemaTestInput) error {
			return nil
		}),
		"void": RouteVoidAction((*gitlabclient.Client)(nil), func(context.Context, *gitlabclient.Client, routeSchemaTestInput) error {
			return nil
		}),
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	AddMetaTool(server, "test_meta", "Test meta tool.", routes, nil, nil)
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
	session, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })

	voidResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "test_meta",
		Arguments: map[string]any{
			"action": "void",
			"params": map[string]any{"id": 1},
		},
	})
	if err != nil {
		t.Fatalf("CallTool(void): %v", err)
	}
	if voidResult.IsError {
		t.Fatalf("CallTool(void) returned IsError result: %#v", voidResult)
	}
	if len(voidResult.Content) == 0 {
		t.Fatal("CallTool(void) returned no content")
	}
	var voidOut VoidOutput
	rawVoid, err := json.Marshal(voidResult.StructuredContent)
	if err != nil {
		t.Fatalf("marshal void structured content: %v", err)
	}
	err = json.Unmarshal(rawVoid, &voidOut)
	if err != nil {
		t.Fatalf("unmarshal void structured content: %v", err)
	}
	if voidOut.Status != "success" || voidOut.Message == "" {
		t.Fatalf("void structured content = %+v, want success status and message", voidOut)
	}

	deleteResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "test_meta",
		Arguments: map[string]any{
			"action": "delete",
			"params": map[string]any{"id": 1, "confirm": true},
		},
	})
	if err != nil {
		t.Fatalf("CallTool(delete): %v", err)
	}
	if deleteResult.IsError {
		t.Fatalf("CallTool(delete) returned IsError result: %#v", deleteResult)
	}
	var deleteOut DeleteOutput
	rawDelete, err := json.Marshal(deleteResult.StructuredContent)
	if err != nil {
		t.Fatalf("marshal delete structured content: %v", err)
	}
	err = json.Unmarshal(rawDelete, &deleteOut)
	if err != nil {
		t.Fatalf("unmarshal delete structured content: %v", err)
	}
	if deleteOut.Status != "success" || deleteOut.Message == "" {
		t.Fatalf("delete structured content = %+v, want success status and message", deleteOut)
	}
}

// TestDestructiveVoidActionWithRequest_HandlerError_PropagatesError verifies
// that request-aware destructive void routes propagate handler errors.
func TestDestructiveVoidActionWithRequest_HandlerError_PropagatesError(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("request delete failed")
	route := DestructiveVoidActionWithRequest((*gitlabclient.Client)(nil),
		func(_ context.Context, _ *mcp.CallToolRequest, _ *gitlabclient.Client, _ routeSchemaTestInput) error {
			return wantErr
		})

	result, err := route.Handler(context.Background(), map[string]any{"id": 1})
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want %v", err, wantErr)
	}
	if result != nil {
		t.Fatalf("result = %#v, want nil", result)
	}
}

// TestWrapVoidActionWithRequest_Success_ReturnsNil verifies that request-aware
// void wrappers return nil output when the handler succeeds.
func TestWrapVoidActionWithRequest_Success_ReturnsNil(t *testing.T) {
	t.Parallel()

	wrapped := WrapVoidActionWithRequest((*gitlabclient.Client)(nil),
		func(_ context.Context, _ *mcp.CallToolRequest, _ *gitlabclient.Client, _ routeSchemaTestInput) error {
			return nil
		})

	result, err := wrapped(context.Background(), map[string]any{"id": 1})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != nil {
		t.Fatalf("result = %#v, want nil", result)
	}
}

// TestWrapVoidActionWithRequest_Error_PropagatesError verifies that
// request-aware void wrappers return handler errors unchanged.
func TestWrapVoidActionWithRequest_Error_PropagatesError(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("wrap void request error")
	wrapped := WrapVoidActionWithRequest((*gitlabclient.Client)(nil),
		func(_ context.Context, _ *mcp.CallToolRequest, _ *gitlabclient.Client, _ routeSchemaTestInput) error {
			return wantErr
		})

	result, err := wrapped(context.Background(), map[string]any{"id": 1})
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want %v", err, wantErr)
	}
	if result != nil {
		t.Fatalf("result = %#v, want nil", result)
	}
}

// TestWrapVoidActionWithRequest_UnmarshalError_ReturnsError verifies that
// request-aware void wrappers reject invalid params before calling the handler.
func TestWrapVoidActionWithRequest_UnmarshalError_ReturnsError(t *testing.T) {
	t.Parallel()

	wrapped := WrapVoidActionWithRequest((*gitlabclient.Client)(nil),
		func(_ context.Context, _ *mcp.CallToolRequest, _ *gitlabclient.Client, _ routeSchemaTestInput) error {
			return nil
		})

	// Pass a param with the wrong type to trigger UnmarshalParams error.
	result, err := wrapped(context.Background(), map[string]any{"id": "not-an-int"})
	if err == nil {
		t.Fatal("expected error for invalid params, got nil")
	}
	if result != nil {
		t.Fatalf("result = %#v, want nil on error", result)
	}
}

// TestNormalizeActionAliasForParams_EnvironmentRouting verifies that the
// param-shape-based routing for gitlab_environment/get dispatches to
// protected_get when the params contain a non-numeric environment identifier,
// and falls back to the plain get action otherwise.
func TestNormalizeActionAliasForParams_EnvironmentRouting(t *testing.T) {
	routes := ActionMap{
		"get":           Route(nil),
		"protected_get": Route(nil),
	}

	tests := []struct {
		name     string
		toolName string
		action   string
		params   map[string]any
		want     string
	}{
		{
			name:     "named environment routes to protected_get",
			toolName: "gitlab_environment",
			action:   "get",
			params:   map[string]any{"environment": "staging"},
			want:     "protected_get",
		},
		{
			name:     "non-numeric environment_id routes to protected_get",
			toolName: "gitlab_environment",
			action:   "get",
			params:   map[string]any{"environment_id": "staging"},
			want:     "protected_get",
		},
		{
			name:     "numeric environment_id stays on get",
			toolName: "gitlab_environment",
			action:   "get",
			params:   map[string]any{"environment_id": "42"},
			want:     "get",
		},
		{
			name:     "non-matching tool name returns action unchanged",
			toolName: "gitlab_project",
			action:   "get",
			params:   map[string]any{"environment": "staging"},
			want:     "get",
		},
		{
			name:     "non-get action returns unchanged",
			toolName: "gitlab_environment",
			action:   "list",
			params:   map[string]any{"environment": "staging"},
			want:     "list",
		},
		{
			name:     "protected_get missing from routes falls back to get",
			toolName: "gitlab_environment",
			action:   "get",
			params:   map[string]any{"environment": "staging"},
			want:     "get",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := routes
			if tc.name == "protected_get missing from routes falls back to get" {
				r = ActionMap{"get": Route(nil)}
			}
			got := NormalizeActionAliasForParams(tc.toolName, tc.action, tc.params, r)
			if got != tc.want {
				t.Fatalf("NormalizeActionAliasForParams(%q, %q, %v) = %q, want %q",
					tc.toolName, tc.action, tc.params, got, tc.want)
			}
		})
	}
}

// TestHasProtectedEnvironmentNameParam_VariousCases verifies the param-shape
// detection helper that distinguishes named environments from numeric IDs.
func TestHasProtectedEnvironmentNameParam_VariousCases(t *testing.T) {
	tests := []struct {
		name   string
		params map[string]any
		want   bool
	}{
		{
			name:   "empty params returns false",
			params: map[string]any{},
			want:   false,
		},
		{
			name:   "nil params returns false",
			params: nil,
			want:   false,
		},
		{
			name:   "environment key present returns true",
			params: map[string]any{"environment": "staging"},
			want:   true,
		},
		{
			name:   "numeric environment_id returns false",
			params: map[string]any{"environment_id": "42"},
			want:   false,
		},
		{
			name:   "non-numeric environment_id returns true",
			params: map[string]any{"environment_id": "staging"},
			want:   true,
		},
		{
			name:   "float-like environment_id string returns true",
			params: map[string]any{"environment_id": "3.14"},
			want:   true,
		},
		{
			name:   "unrelated param does not match",
			params: map[string]any{"project_id": "my/project"},
			want:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := hasProtectedEnvironmentNameParam(tc.params)
			if got != tc.want {
				t.Fatalf("hasProtectedEnvironmentNameParam(%v) = %v, want %v", tc.params, got, tc.want)
			}
		})
	}
}

// TestFieldTiers_NilType_ReturnsNil verifies that [FieldTiers] returns nil
// for a nil reflect.Type instead of panicking.
func TestFieldTiers_NilType_ReturnsNil(t *testing.T) {
	if got := FieldTiers(nil); got != nil {
		t.Errorf("FieldTiers(nil) = %v, want nil", got)
	}
}

// TestFieldTiers_PointerType_Dereferences verifies that [FieldTiers]
// dereferences pointer types to their struct element before collecting
// tier tags.
func TestFieldTiers_PointerType_Dereferences(t *testing.T) {
	type tiered struct {
		Plan string `json:"plan" tier:"premium"`
	}
	got := FieldTiers(reflect.TypeFor[*tiered]())
	if got["plan"] != "premium" {
		t.Errorf("FieldTiers(*tiered) = %v, want plan:premium", got)
	}
}

// TestFieldTiers_NonStructType_ReturnsNil verifies that [FieldTiers] returns
// nil for non-struct kinds, which carry no field tier metadata.
func TestFieldTiers_NonStructType_ReturnsNil(t *testing.T) {
	if got := FieldTiers(reflect.TypeFor[string]()); got != nil {
		t.Errorf("FieldTiers(string) = %v, want nil", got)
	}
}

// TestFieldTiers_UnexportedField_Skipped verifies that unexported,
// non-anonymous struct fields are skipped while exported tier-tagged fields
// are still collected.
func TestFieldTiers_UnexportedField_Skipped(t *testing.T) {
	got := FieldTiers(reflect.TypeOf(struct {
		hidden string // present only to exercise the unexported-field skip branch via reflection.
		Public string `json:"public" tier:"ultimate"`
	}{}))
	if len(got) != 1 || got["public"] != "ultimate" {
		t.Errorf("FieldTiers(unexported+exported) = %v, want only public:ultimate", got)
	}
}

// Schema-driven alias explanations.

// TestNormalizeParamAliasesForSchemaWithExplanation_IIDAlias verifies that a
// bare "iid" parameter is explained as an alias of the schema's single
// *_iid property when the schema does not accept "iid" directly.
func TestNormalizeParamAliasesForSchemaWithExplanation_IIDAlias(t *testing.T) {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"mr_iid": map[string]any{"type": "integer"},
		},
	}
	params := map[string]any{"iid": 5}

	_, explanations := NormalizeParamAliasesForSchemaWithExplanation(params, schema)

	found := false
	for _, e := range explanations {
		if e.Alias == "iid" && e.Canonical == "mr_iid" {
			found = true
		}
	}
	if !found {
		t.Errorf("explanations = %+v, want iid → mr_iid entry", explanations)
	}
}

// TestNormalizeParamAliasesForSchemaWithExplanation_EnvironmentIDAlias
// verifies that "environment_id" is explained as an alias of the schema's
// "environment" property when the schema accepts "environment" but not
// "environment_id".
func TestNormalizeParamAliasesForSchemaWithExplanation_EnvironmentIDAlias(t *testing.T) {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"environment": map[string]any{"type": "string"},
		},
	}
	params := map[string]any{"environment_id": 7}

	_, explanations := NormalizeParamAliasesForSchemaWithExplanation(params, schema)

	found := false
	for _, e := range explanations {
		if e.Alias == "environment_id" && e.Canonical == "environment" {
			found = true
		}
	}
	if !found {
		t.Errorf("explanations = %+v, want environment_id → environment entry", explanations)
	}
}

// Encoded path identifiers.

// TestDecodeEncodedPathIdentifier_InvalidEscape_ReturnsFalse verifies that a
// value containing "%2f" but with a malformed trailing escape sequence is
// rejected (url.PathUnescape error) instead of being partially decoded.
func TestDecodeEncodedPathIdentifier_InvalidEscape_ReturnsFalse(t *testing.T) {
	decoded, ok := DecodeEncodedPathIdentifier("group%2fproject%")
	if ok || decoded != "" {
		t.Errorf("DecodeEncodedPathIdentifier(invalid escape) = (%q, %v), want (\"\", false)", decoded, ok)
	}
}

// TestPlainPath_DecodesOnlyAnEncodedSlash verifies that PlainPath decodes a
// path carrying an encoded "/" once, in either case, and hands every other
// value back as it came: a plain path, a name that merely contains a "%", a
// value whose escapes do not parse, and the empty string.
func TestPlainPath_DecodesOnlyAnEncodedSlash(t *testing.T) {
	cases := []struct{ in, want string }{
		{"src%2Fmain.go", "src/main.go"},
		{"src%2fmain.go", "src/main.go"},
		{"dir%2Fsub%20page", "dir/sub page"},
		{"src/main.go", "src/main.go"},
		{"100%.txt", "100%.txt"},
		{"a%20b.txt", "a%20b.txt"},
		{"dir%2Fpage%", "dir%2Fpage%"},
		{"", ""},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			if got := PlainPath(c.in); got != c.want {
				t.Errorf("PlainPath(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// File path alias normalization.

// TestNormalizeFilePathAlias_ExistingFilename_NoRewrite verifies that
// normalizeFilePathAlias leaves params untouched when the output already
// carries a "filename" value, so a caller-provided filename is never
// overwritten by the file_path split.
func TestNormalizeFilePathAlias_ExistingFilename_NoRewrite(t *testing.T) {
	out := map[string]any{"file_path": "docs/readme.md", "filename": "custom.md"}
	accepts := func(name string) bool { return name == "path" || name == "filename" }
	cloned := false
	clone := func() map[string]any {
		cloned = true
		return maps.Clone(out)
	}

	normalizeFilePathAlias(out, accepts, clone)

	if cloned {
		t.Error("normalizeFilePathAlias cloned params despite existing filename")
	}
	if _, hasPath := out["path"]; hasPath {
		t.Errorf("normalizeFilePathAlias added path key: %v", out)
	}
}

// JSON field reflection fallbacks.

// EmbeddedID is a named non-struct type embedded anonymously in test structs
// to exercise the empty-JSON-name fallback: anonymous fields yield an empty
// jsonFieldName, and non-struct kinds cannot be flattened, so the collectors
// must fall back to the Go field name. Exported so the embedded field is not
// skipped by the unexported-field guard.
type EmbeddedID int

// TestCollectJSONFieldNames_AnonymousNonStruct_UsesGoFieldName verifies that
// an anonymous embedded non-struct field (which has no JSON tag name and
// cannot be flattened) falls back to its Go field name when collecting
// accepted parameter names.
func TestCollectJSONFieldNames_AnonymousNonStruct_UsesGoFieldName(t *testing.T) {
	fields := map[string]struct{}{}
	collectJSONFieldNames(reflect.TypeOf(struct{ EmbeddedID }{}), fields)
	if _, ok := fields["EmbeddedID"]; !ok {
		t.Errorf("collectJSONFieldNames(embedded non-struct) = %v, want EmbeddedID key", fields)
	}
}

// TestCollectJSONFieldTypes_AnonymousNonStruct_UsesGoFieldName verifies that
// jsonFieldTypes falls back to the Go field name for an anonymous embedded
// non-struct field, mirroring encoding/json field promotion.
func TestCollectJSONFieldTypes_AnonymousNonStruct_UsesGoFieldName(t *testing.T) {
	fields := jsonFieldTypes(reflect.TypeOf(struct{ EmbeddedID }{}))
	if got, ok := fields["EmbeddedID"]; !ok || got.Kind() != reflect.Int {
		t.Errorf("jsonFieldTypes(embedded non-struct) = %v, want EmbeddedID:int", fields)
	}
}

// UnmarshalParams edge cases.

// TestUnmarshalParams_UnmarshalableValue_ReturnsValidationError verifies
// that a parameter value that cannot be serialized to JSON (a function)
// produces a ParamValidationError from the initial json.Marshal step.
func TestUnmarshalParams_UnmarshalableValue_ReturnsValidationError(t *testing.T) {
	type input struct {
		X any `json:"x"`
	}
	_, err := UnmarshalParams[input](map[string]any{"x": func() {}})
	if err == nil {
		t.Fatal("UnmarshalParams(func value) error = nil, want marshal error")
	}
	if _, ok := errors.AsType[*ParamValidationError](err); !ok {
		t.Errorf("UnmarshalParams(func value) error = %T, want *ParamValidationError", err)
	}
}

// TestUnmarshalParams_MapTarget_RetriesWithBroadCoercion verifies the legacy
// retry path: for a map target (no reflectable JSON fields, so the typed
// coercion pipeline is skipped) a numeric string fails strict unmarshalling
// first and then succeeds after coerceNumericStrings converts it.
func TestUnmarshalParams_MapTarget_RetriesWithBroadCoercion(t *testing.T) {
	got, err := UnmarshalParams[map[string]int](map[string]any{"n": "5"})
	if err != nil {
		t.Fatalf("UnmarshalParams(map target, numeric string) error = %v", err)
	}
	if got["n"] != 5 {
		t.Errorf("UnmarshalParams(map target) = %v, want n:5", got)
	}
}

// TestUnmarshalParams_MapTarget_NaNRetryMarshalFails verifies that when the
// broad numeric coercion retry produces a value JSON cannot encode (the
// string "NaN" parses to a float64 NaN), the retry marshal fails and the
// original strict unmarshal error is preserved.
func TestUnmarshalParams_MapTarget_NaNRetryMarshalFails(t *testing.T) {
	_, err := UnmarshalParams[map[string]int](map[string]any{"n": "NaN"})
	if err == nil {
		t.Fatal("UnmarshalParams(map target, NaN string) error = nil, want error")
	}
	if _, ok := errors.AsType[*ParamValidationError](err); !ok {
		t.Errorf("UnmarshalParams(NaN string) error = %T, want *ParamValidationError", err)
	}
}

// Structured value coercion.

// TestCoerceStructuredValue_PointerSliceElem_WrapsObject verifies that a
// single JSON object destined for a slice of struct pointers is wrapped in
// a one-element list after the pointer element type is dereferenced.
func TestCoerceStructuredValue_PointerSliceElem_WrapsObject(t *testing.T) {
	type rule struct {
		A int `json:"a"`
	}
	coerced, changed := coerceStructuredValue("rules", map[string]any{"a": 1}, reflect.TypeFor[[]*rule]())
	if !changed {
		t.Fatal("coerceStructuredValue(map for []*struct) changed = false, want true")
	}
	items, ok := coerced.([]any)
	if !ok || len(items) != 1 {
		t.Errorf("coerceStructuredValue(map for []*struct) = %v, want single-item list", coerced)
	}
}

// TestCoerceStructuredValue_StringForStructSlice_Unchanged verifies that a
// scalar string that is neither an object, a role name, nor a list is left
// untouched for a slice-of-struct field.
func TestCoerceStructuredValue_StringForStructSlice_Unchanged(t *testing.T) {
	type rule struct {
		A int `json:"a"`
	}
	coerced, changed := coerceStructuredValue("rules", "hello", reflect.TypeFor[[]rule]())
	if changed || coerced != "hello" {
		t.Errorf("coerceStructuredValue(string for []struct) = (%v, %v), want (hello, false)", coerced, changed)
	}
}

// TestCoerceStructuredValue_NonRoleScalarItems_Unchanged verifies that list
// items that are neither objects nor GitLab role names are kept as-is and
// the overall value is reported unchanged.
func TestCoerceStructuredValue_NonRoleScalarItems_Unchanged(t *testing.T) {
	type rule struct {
		A int `json:"a"`
	}
	value := []any{"not-a-role"}
	coerced, changed := coerceStructuredValue("rules", value, reflect.TypeFor[[]rule]())
	if changed {
		t.Errorf("coerceStructuredValue(scalar items) changed = true, want false")
	}
	if !reflect.DeepEqual(coerced, value) {
		t.Errorf("coerceStructuredValue(scalar items) = %v, want %v", coerced, value)
	}
}

// TestCoerceStructuredValue_WhatNeedsNoRewrite_IsReportedUnchanged verifies
// the two shapes a slice-of-struct field accepts as they are: a role name for
// a struct with no access_level, which has nowhere to go, and a list whose
// objects the field normalization leaves exactly as they were, which must not
// be reported as a change.
func TestCoerceStructuredValue_WhatNeedsNoRewrite_IsReportedUnchanged(t *testing.T) {
	type rule struct {
		A int `json:"a"`
	}
	for _, testCase := range []struct {
		name  string
		value any
	}{
		{name: "role name for a struct without access_level", value: "developer"},
		{name: "objects the normalization keeps", value: []any{map[string]any{"a": float64(1)}}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			coerced, changed := coerceStructuredValue("rules", testCase.value, reflect.TypeFor[[]rule]())
			if changed || !reflect.DeepEqual(coerced, testCase.value) {
				t.Errorf("coerceStructuredValue() = (%#v, %v), want (%#v, false)", coerced, changed, testCase.value)
			}
		})
	}
}

// TestNormalizeStructuredObjectFields_ApprovalAliasBesideItsCanonical_KeepsTheCanonical
// verifies an approval-count alias sent beside required_approvals is dropped
// and the canonical value kept, rather than overwritten by the alias.
func TestNormalizeStructuredObjectFields_ApprovalAliasBesideItsCanonical_KeepsTheCanonical(t *testing.T) {
	type rule struct {
		RequiredApprovals int `json:"required_approvals"`
	}
	got := normalizeStructuredObjectFields(map[string]any{"required_approvals": 2, "approval_count": 5}, reflect.TypeFor[rule]())
	if want := map[string]any{"required_approvals": 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("normalizeStructuredObjectFields() = %#v, want %#v", got, want)
	}
}

// TestNormalizeStructuredObjectFields_NoReflectableFields_ReturnsValue
// verifies that objects targeted at a struct without JSON fields are
// returned unchanged.
func TestNormalizeStructuredObjectFields_NoReflectableFields_ReturnsValue(t *testing.T) {
	value := map[string]any{"x": 1}
	got := normalizeStructuredObjectFields(value, reflect.TypeFor[struct{}]())
	if !reflect.DeepEqual(got, value) {
		t.Errorf("normalizeStructuredObjectFields(empty struct) = %v, want %v", got, value)
	}
}

// TestNormalizeStructuredObjectFields_ApprovalCountWithoutPrincipal_AddsNoAccessLevel
// verifies that an approval-rule object carrying only a required approval
// count, under its name or an alias, comes out with no grantee added.
//
// GitLab refuses an approval rule that names none of access_level, user_id
// and group_id, and the protected environment handlers refuse it before it is
// sent, with words that name the rule. Decoding used to give such a rule the
// Maintainer role, so on the meta and dynamic surfaces the call reached GitLab
// as a rule letting Maintainers approve, and an update of an existing rule
// moved its grantee to them, while the individual surface's schema refused the
// same call. The alias still becomes required_approvals.
func TestNormalizeStructuredObjectFields_ApprovalCountWithoutPrincipal_AddsNoAccessLevel(t *testing.T) {
	type approvalRule struct {
		ID                *int64 `json:"id,omitempty"`
		RequiredApprovals *int64 `json:"required_approvals,omitempty"`
		AccessLevel       *int   `json:"access_level,omitempty"`
		UserID            *int64 `json:"user_id,omitempty"`
		GroupID           *int64 `json:"group_id,omitempty"`
	}
	tests := []struct {
		name  string
		value map[string]any
		want  map[string]any
	}{
		{name: "the count alone", value: map[string]any{"required_approvals": 2}, want: map[string]any{"required_approvals": 2}},
		{name: "the count under an alias", value: map[string]any{"approvals_required": 2}, want: map[string]any{"required_approvals": 2}},
		{name: "an existing rule's id and its count", value: map[string]any{"id": 7, "required_approvals": 3}, want: map[string]any{"id": 7, "required_approvals": 3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeStructuredObjectFields(tt.value, reflect.TypeFor[approvalRule]())
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("normalizeStructuredObjectFields(%v) = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}

// Numeric slice coercion.

// TestCoerceSliceValueForTargetType_PointerElem_CoercesStrings verifies that
// pointer element types are dereferenced before the numeric-kind check so
// numeric strings inside a []*int value are still coerced.
func TestCoerceSliceValueForTargetType_PointerElem_CoercesStrings(t *testing.T) {
	coerced, changed, err := coerceSliceValueForTargetType("ids", []any{"5"}, reflect.TypeFor[*int]())
	if err != nil {
		t.Fatalf("coerceSliceValueForTargetType([]*int) error = %v", err)
	}
	if !changed {
		t.Fatal("coerceSliceValueForTargetType([]*int) changed = false, want true")
	}
	items, ok := coerced.([]any)
	if !ok || len(items) != 1 || items[0] != int64(5) {
		t.Errorf("coerceSliceValueForTargetType([]*int) = %v, want [5]", coerced)
	}
}

// TestCoerceSliceValueForTargetType_NonSliceValue_Unchanged verifies that a
// non-list value for a numeric slice element type is returned unchanged
// without error.
func TestCoerceSliceValueForTargetType_NonSliceValue_Unchanged(t *testing.T) {
	coerced, changed, err := coerceSliceValueForTargetType("ids", 42, reflect.TypeFor[int]())
	if err != nil || changed || coerced != 42 {
		t.Errorf("coerceSliceValueForTargetType(non-slice) = (%v, %v, %v), want (42, false, nil)", coerced, changed, err)
	}
}

// Schema-driven coercion no-ops.

// TestCoerceSchemaParamValue_NumberProperty_NonNumericString_Unchanged
// verifies that values for a number-typed schema property that cannot be
// parsed as floats are passed through unchanged.
func TestCoerceSchemaParamValue_NumberProperty_NonNumericString_Unchanged(t *testing.T) {
	property := map[string]any{"type": "number"}
	got, changed := coerceSchemaParamValue("weight", "abc", property)
	if changed || got != "abc" {
		t.Errorf("coerceSchemaParamValue(number, non-numeric) = (%v, %v), want (abc, false)", got, changed)
	}
}

// TestCoerceSchemaParamValue_IntegerProperty_UncoercibleValue_Unchanged
// verifies the integer branch's refusals: a string that is not a whole number
// and a value of another kind entirely are passed through untouched for the
// schema validator to answer, rather than guessed into a number, and are not
// reported as coerced.
func TestCoerceSchemaParamValue_IntegerProperty_UncoercibleValue_Unchanged(t *testing.T) {
	property := map[string]any{"type": "integer"}
	tests := []struct {
		name  string
		value any
	}{
		{name: "a string that is not a number", value: "twenty"},
		{name: "a string with a fraction", value: "2.5"},
		{name: "a boolean", value: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, changed := coerceSchemaParamValue("per_page", tt.value, property)
			if changed || got != tt.value {
				t.Errorf("coerceSchemaParamValue(integer, %#v) = (%#v, %v), want (%#v, false)", tt.value, got, changed, tt.value)
			}
		})
	}
}

// TestIsWholeFloat_Kinds_OnlyAWholeFloatCounts verifies the predicate
// valueMatchesDeclaredType leans on for a decoded JSON number: a whole float of
// either width is one, a fraction is not, and a value that is not a float at
// all, integer kinds included, is not, since those are answered before it.
func TestIsWholeFloat_Kinds_OnlyAWholeFloatCounts(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  bool
	}{
		{name: "a whole float64", value: float64(42), want: true},
		{name: "a whole float32", value: float32(7), want: true},
		{name: "a float64 fraction", value: 4.5, want: false},
		{name: "a float32 fraction", value: float32(0.25), want: false},
		{name: "a float64 of 2^63, past int64", value: math.Ldexp(1, 63), want: true},
		{name: "a float64 of -2^64, past int64", value: -math.Ldexp(1, 64), want: true},
		{name: "a float64 of 1e300", value: 1e300, want: true},
		{name: "a float32 of 2^100", value: float32(math.Ldexp(1, 100)), want: true},
		{name: "positive infinity", value: math.Inf(1), want: false},
		{name: "negative infinity", value: math.Inf(-1), want: false},
		{name: "a float32 infinity", value: float32(math.Inf(1)), want: false},
		{name: "NaN", value: math.NaN(), want: false},
		{name: "an int", value: 42, want: false},
		{name: "a string", value: "42", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isWholeFloat(tt.value); got != tt.want {
				t.Errorf("isWholeFloat(%#v) = %t, want %t", tt.value, got, tt.want)
			}
		})
	}
}

// TestCoerceSchemaParamValue_ValueAlreadyMatchesDeclaredType_Unchanged pins
// the rule the two-type ID properties made necessary: coercion repairs a value
// that does not fit the schema and never rewrites one that does.
//
// It is a regression test with a history. When project_id began declaring both
// string and integer, the integer branch ran first and turned the string "42"
// into the number 42, so a safe mode preview echoed an argument the caller had
// not sent. Only a cmd/server test noticed, and by accident.
func TestCoerceSchemaParamValue_ValueAlreadyMatchesDeclaredType_Unchanged(t *testing.T) {
	bothTypes := map[string]any{"type": []any{"string", "integer"}}

	cases := []struct {
		name     string
		param    string
		value    any
		property map[string]any
		want     any
	}{
		{"a string ID stays a string", "project_id", "42", bothTypes, "42"},
		{"a numeric ID stays a number", "project_id", float64(42), bothTypes, float64(42)},
		{"a path is never numeric", "project_id", "group/project", bothTypes, "group/project"},
		{"a plain string property is untouched", "name", "42", map[string]any{"type": "string"}, "42"},
		{"a boolean matching its type is untouched", "archived", true, map[string]any{"type": "boolean"}, true},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, changed := coerceSchemaParamValue(testCase.param, testCase.value, testCase.property)
			if changed {
				t.Errorf("coerceSchemaParamValue(%v) reported a change to %v, and the value already fits the schema",
					testCase.value, got)
			}
			if got != testCase.want {
				t.Errorf("coerceSchemaParamValue(%v) = %v, want %v", testCase.value, got, testCase.want)
			}
		})
	}
}

// TestSchemaPropertyTakes_EachKindAndCoercion pins which values a parameter
// takes, the question the dynamic surface asks before it offers an unknown
// parameter's nearest name (issue 1333): one of the property's declared types,
// the three JSON kinds valueMatchesDeclaredType leaves out among them, or one
// the dispatchers coerce into a declared type, and anything at all when the
// property declares no type to judge by.
func TestSchemaPropertyTakes_EachKindAndCoercion(t *testing.T) {
	integer := map[string]any{"type": "integer"}
	text := map[string]any{"type": "string"}
	nullableText := map[string]any{"type": []any{"string", "null"}}

	cases := []struct {
		name     string
		param    string
		value    any
		property any
		want     bool
	}{
		{"a property that is not an object takes anything", "job", float64(7), true, true},
		{"a property that declares no type takes anything", "job", float64(7), map[string]any{"description": "x"}, true},
		{"a string takes a string property", "job", "build", text, true},
		{"a number does not take a name", "job", float64(7), text, false},
		{"a whole number takes the string of an ID", "job_id", float64(7), text, true},
		{"a number written as text takes an integer property", "job_id", "7", integer, true},
		{"a name does not take an integer property", "job_id", "build", integer, false},
		{"null takes a nullable property", "ref", nil, nullableText, true},
		{"null does not take a plain string property", "ref", nil, text, false},
		{"an array takes an array property", "labels", []any{"a"}, map[string]any{"type": "array"}, true},
		{"an array does not take a string property", "labels", []any{"a"}, text, false},
		{"an object takes an object property", "options", map[string]any{"a": 1}, map[string]any{"type": "object"}, true},
		{"an object does not take a string property", "options", map[string]any{"a": 1}, text, false},
		{"a bool does not take an integer property", "count", true, integer, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SchemaPropertyTakes(tc.param, tc.value, tc.property); got != tc.want {
				t.Errorf("SchemaPropertyTakes(%q, %#v, %#v) = %t, want %t", tc.param, tc.value, tc.property, got, tc.want)
			}
		})
	}
}

// TestValueMatchesDeclaredType_EachScalarKind pins the rule the coercion above
// consults, which the coercion itself cannot show: whichever way this answers
// for a number, the branch below returns the value unchanged, so every case
// here is invisible from outside and the rule was asserted by nothing.
//
// The rule is JSON Schema's, not ours. An integer satisfies a property typed
// "number" as well as one typed "integer", and either alone is enough, so a
// per_page declared only as "number" must not be read as a value that needs
// repairing. A float satisfies "integer" only when it carries a whole number,
// which is the shape every integer takes once encoding/json has decoded it,
// and a fraction has to fail that test rather than pass it: this is the one
// place that decides whether 7.5 may stand in for an integer.
func TestValueMatchesDeclaredType_EachScalarKind(t *testing.T) {
	integer := map[string]any{"type": "integer"}
	number := map[string]any{"type": "number"}
	text := map[string]any{"type": "string"}

	cases := []struct {
		name     string
		value    any
		property map[string]any
		want     bool
	}{
		{"a string against a string property", "42", text, true},
		{"a string against an integer property", "42", integer, false},
		{"a bool against a boolean property", true, map[string]any{"type": "boolean"}, true},
		{"a bool against a string property", true, text, false},
		{"an int against an integer property", 7, integer, true},
		{"an int against a number property", 7, number, true},
		{"an int against a string property", 7, text, false},
		{"a whole float64 against a number property", float64(7), number, true},
		{"a whole float64 against an integer property", float64(7), integer, true},
		{"a fractional float64 against an integer property", float64(7.5), integer, false},
		{"a whole float32 against an integer property", float32(7), integer, true},
		{"a fractional float32 against an integer property", float32(7.5), integer, false},
		{"an object is left to the branch that understands it", map[string]any{}, map[string]any{"type": "object"}, false},
		{"a property that declares no type matches nothing", "42", map[string]any{}, false},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := valueMatchesDeclaredType(testCase.value, testCase.property); got != testCase.want {
				t.Errorf("valueMatchesDeclaredType(%#v, %v) = %v, want %v",
					testCase.value, testCase.property, got, testCase.want)
			}
		})
	}
}

// TestCoerceSchemaParamValue_ValueDoesNotMatch_StillCoerced verifies the other
// half: a value the schema does not admit is still repaired, so the rule above
// narrows the coercion rather than disabling it.
func TestCoerceSchemaParamValue_ValueDoesNotMatch_StillCoerced(t *testing.T) {
	t.Run("a numeric string for an integer property", func(t *testing.T) {
		got, changed := coerceSchemaParamValue("per_page", "20", map[string]any{"type": "integer"})
		if !changed || got != int64(20) {
			t.Errorf("coerceSchemaParamValue(integer, \"20\") = (%v, %v), want (20, true)", got, changed)
		}
	})
	t.Run("a number for a string ID property", func(t *testing.T) {
		got, changed := coerceSchemaParamValue("project_id", float64(42), map[string]any{"type": "string"})
		if !changed || got != "42" {
			t.Errorf("coerceSchemaParamValue(string ID, 42) = (%v, %v), want (\"42\", true)", got, changed)
		}
	})
}

// TestCoerceSchemaArrayValue_NonSliceValue_Unchanged verifies that a scalar
// value for an integer-array schema property is returned unchanged when it
// cannot be interpreted as a list.
func TestCoerceSchemaArrayValue_NonSliceValue_Unchanged(t *testing.T) {
	property := map[string]any{
		"type":  "array",
		"items": map[string]any{"type": "integer"},
	}
	got, changed := coerceSchemaArrayValue("abc", property)
	if changed || got != "abc" {
		t.Errorf("coerceSchemaArrayValue(non-slice) = (%v, %v), want (abc, false)", got, changed)
	}
}

// TestCoerceSingleStringArraysForSchema_NonStringValue_Skipped verifies that
// non-string values for a string-array schema property are not wrapped in a
// single-element list.
func TestCoerceSingleStringArraysForSchema_NonStringValue_Skipped(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"labels": map[string]any{
				"type":  "array",
				"items": map[string]any{"type": "string"},
			},
		},
	}
	params := map[string]any{"labels": 7}
	got := coerceSingleStringArraysForSchema(params, schema)
	if !reflect.DeepEqual(got, params) {
		t.Errorf("coerceSingleStringArraysForSchema(non-string) = %v, want unchanged %v", got, params)
	}
}

// MakeMetaHandler destructive confirmation and error propagation.

// TestMakeMetaHandler_DestructiveDeclined_ReturnsCancelled verifies that a
// destructive route is intercepted by the elicitation confirmation flow and
// that a user decline cancels the action without invoking the handler.
func TestMakeMetaHandler_DestructiveDeclined_ReturnsCancelled(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")

	ss := newConfirmSession(t, func(_ context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "decline"}, nil
	})

	executed := false
	routes := ActionMap{
		"delete": DestructiveRoute(func(_ context.Context, _ map[string]any) (any, error) {
			executed = true
			return map[string]any{"ok": true}, nil
		}),
	}
	handler := MakeMetaHandler("test_tool", routes, nil)
	req := &mcp.CallToolRequest{Session: ss, Params: &mcp.CallToolParamsRaw{Name: "test_tool"}}

	result, raw, err := handler(context.Background(), req, MetaToolInput{Action: "delete", Params: map[string]any{}})
	if err != nil {
		t.Fatalf("handler(destructive declined) error = %v", err)
	}
	if executed {
		t.Error("destructive handler executed despite declined confirmation")
	}
	if raw != nil {
		t.Errorf("handler(destructive declined) raw = %v, want nil", raw)
	}
	if result == nil {
		t.Fatal("handler(destructive declined) result = nil, want cancellation result")
	}
	tc, ok := result.Content[0].(*mcp.TextContent)
	// "declined" rather than "canceled": a user saying no and a dialog being
	// dismissed are different events and now read differently, because the
	// model's next move differs — stop and offer an alternative, versus ask
	// again later.
	if !ok || !strings.Contains(tc.Text, "declined") {
		t.Errorf("handler(destructive declined) content = %+v, want a declined message", result.Content)
	}
}

// TestMakeMetaHandler_HandlerError_Propagated verifies that a generic
// (non-validation) handler error is returned to the MCP framework unchanged
// instead of being converted into an in-band error result.
func TestMakeMetaHandler_HandlerError_Propagated(t *testing.T) {
	wantErr := errors.New("boom")
	routes := ActionMap{
		"fail": Route(func(_ context.Context, _ map[string]any) (any, error) {
			return nil, wantErr
		}),
	}
	handler := MakeMetaHandler("test_tool", routes, nil)

	result, raw, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "fail", Params: map[string]any{}})
	if !errors.Is(err, wantErr) {
		t.Errorf("handler(generic error) error = %v, want %v", err, wantErr)
	}
	if result != nil || raw != nil {
		t.Errorf("handler(generic error) result/raw = %v/%v, want nil/nil", result, raw)
	}
}

// TestMetaSchemaCompileKey_NonOpaqueMode_ReturnsEmpty verifies that schema
// compile caching is disabled (empty key) outside the default opaque
// META_PARAM_SCHEMA mode: compiling a compact or full envelope would change
// what it serializes to, so those modes are shared as maps instead.
func TestMetaSchemaCompileKey_NonOpaqueMode_ReturnsEmpty(t *testing.T) {
	restore := SetMetaParamSchemaModeScoped(MetaParamSchemaCompact)
	defer restore()

	routes := ActionMap{
		"list": Route(func(_ context.Context, _ map[string]any) (any, error) { return map[string]any{}, nil }),
	}
	if key := metaSchemaCompileKey("gitlab_test", routes); key != "" {
		t.Errorf("metaSchemaCompileKey(compact mode) = %q, want empty", key)
	}
}

// TestMetaEnvelopeKey_NamesSharedSchemasByIdentity verifies the key a compact
// or full envelope is shared under: a routes map whose schemas are all shared
// (or absent) is named by mode, action and schema identity, and one carrying
// any schema nobody shared has no durable key.
func TestMetaEnvelopeKey_NamesSharedSchemasByIdentity(t *testing.T) {
	noop := func(_ context.Context, _ map[string]any) (any, error) { return map[string]any{}, nil }
	shared := map[string]any{"type": "object"}
	ShareSchema(shared)
	identity, _ := SharedSchemaIdentity(shared)
	private := map[string]any{"type": "object"}
	guidance := map[string]ParameterGuidance{"project_id": {SemanticRole: "project"}}
	if ParameterGuidanceIdentity(guidance) == "" {
		t.Fatal("ParameterGuidanceIdentity() of a non-empty guidance is empty, so the key could not tell it apart")
	}

	cases := []struct {
		name   string
		routes ActionMap
		want   string
		wantOK bool
	}{
		{
			name:   "absent schemas are cacheable",
			routes: ActionMap{"list": Route(noop)},
			want:   "meta|full|list=nil|destructive=false|guidance=",
			wantOK: true,
		},
		{
			name:   "shared schemas are named by identity",
			routes: ActionMap{"list": Route(noop), "get": {Handler: noop, InputSchema: shared}},
			want:   "meta|full|get=" + identity + "|destructive=false|guidance=|list=nil|destructive=false|guidance=",
			wantOK: true,
		},
		{
			// The served params of a destructive action carry confirm, and
			// those of a guided one its guidance, so one schema served under
			// two routes that differ there is two envelopes.
			name:   "the destructive flag and the guidance are part of the key",
			routes: ActionMap{"delete": {Handler: noop, InputSchema: shared, Destructive: true, ParameterGuidance: guidance}},
			want:   "meta|full|delete=" + identity + "|destructive=true|guidance=" + ParameterGuidanceIdentity(guidance),
			wantOK: true,
		},
		{
			name:   "a private schema has no durable key",
			routes: ActionMap{"get": {Handler: noop, InputSchema: shared}, "create": {Handler: noop, InputSchema: private}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key, ok := metaEnvelopeKey(tc.routes, MetaParamSchemaFull)
			if key != tc.want || ok != tc.wantOK {
				t.Errorf("metaEnvelopeKey() = %q, %t, want %q, %t", key, ok, tc.want, tc.wantOK)
			}
		})
	}
}

// TestMetaToolSchema_NonOpaqueMode_SharesTheEnvelope verifies a compact or
// full envelope over shared schemas is built once and served to every caller
// as one shared map, while an envelope over a private schema is built per
// call and shared with nobody, and the opaque envelope is always fresh since
// it is compiled and cached by name downstream.
func TestMetaToolSchema_NonOpaqueMode_SharesTheEnvelope(t *testing.T) {
	noop := func(_ context.Context, _ map[string]any) (any, error) { return map[string]any{}, nil }
	shared := map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}}}
	ShareSchema(shared)
	sharedRoutes := ActionMap{"get": {Handler: noop, InputSchema: shared}}
	privateRoutes := ActionMap{"get": {Handler: noop, InputSchema: map[string]any{"type": "object"}}}

	for _, mode := range []string{MetaParamSchemaCompact, MetaParamSchemaFull} {
		t.Run(mode, func(t *testing.T) {
			restore := SetMetaParamSchemaModeScoped(mode)
			defer restore()

			first := MetaToolSchema(sharedRoutes)
			second := MetaToolSchema(sharedRoutes)
			if !sameMap(first, second) {
				t.Error("MetaToolSchema(shared routes) built two envelopes, want one shared")
			}
			if !SchemaShared(first) {
				t.Error("the shared envelope was not registered as shared")
			}
			if want := BuildMetaToolSchema(sharedRoutes, mode); !reflect.DeepEqual(first, want) {
				t.Errorf("shared envelope = %#v, want the envelope BuildMetaToolSchema builds", first)
			}
			if sameMap(MetaToolSchema(privateRoutes), MetaToolSchema(privateRoutes)) {
				t.Error("MetaToolSchema(private routes) shared an envelope nobody registered")
			}
		})
	}

	restore := SetMetaParamSchemaModeScoped(MetaParamSchemaOpaque)
	defer restore()
	if sameMap(MetaToolSchema(sharedRoutes), MetaToolSchema(sharedRoutes)) {
		t.Error("MetaToolSchema(opaque) shared an envelope, want a fresh one for the compile cache")
	}
}

// TestFinishToolResult_UnsettableResult_ReturnsOriginal verifies that a
// result value whose type cannot hold hints (a channel) is returned
// unchanged even when the call result carries next-step hints.
func TestFinishToolResult_UnsettableResult_ReturnsOriginal(t *testing.T) {
	callResult := &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.TextContent{Text: "Done.\n\n---\n💡 **Next steps:**\n- Use gitlab_list_projects\n"},
	}}
	result := make(chan int)

	_, got := FinishToolResult(callResult, result, ActionRoute{}, nil)

	gotChan, ok := got.(chan int)
	if !ok || gotChan != result {
		t.Errorf("FinishToolResult(chan) = %v, want original channel", got)
	}
}

// aliasStructInput is a small struct with JSON-tagged fields used to drive
// reflect-based helpers that introspect a target type's fields.
type aliasStructInput struct {
	ProjectID StringOrInt `json:"project_id"`
	MRIID     int64       `json:"merge_request_iid"`
	Name      string      `json:"name"`
	Paused    bool        `json:"paused"`
}

// accessLevelEntryInput mirrors the GitLab protected-branch access level
// shape so structured-value coercion has a struct target to inspect.
type accessLevelEntryInput struct {
	AccessLevel       *int   `json:"access_level"`
	RequiredApprovals *int64 `json:"required_approvals"`
}

// TestStructHasJSONField verifies structHasJSONField returns true for
// fields with JSON tags, false for unexported or absent fields, and
// handles nil, pointer, and non-struct target types defensively.
func TestStructHasJSONField(t *testing.T) {
	target := reflect.TypeFor[aliasStructInput]()

	if !structHasJSONField(target, "project_id") {
		t.Error("structHasJSONField(project_id) = false, want true")
	}
	if !structHasJSONField(target, "merge_request_iid") {
		t.Error("structHasJSONField(merge_request_iid) = false, want true")
	}
	if structHasJSONField(target, "missing") {
		t.Error("structHasJSONField(missing) = true, want false")
	}
	if structHasJSONField(target, "MRIID") {
		t.Error("structHasJSONField(MRIID, no json tag) = true, want false")
	}
	if structHasJSONField(reflect.TypeFor[int](), "x") {
		t.Error("structHasJSONField(non-struct) = true, want false")
	}
	if structHasJSONField(nil, "x") {
		t.Error("structHasJSONField(nil) = true, want false")
	}
}

// TestValidGitLabRoleAccessLevelDirect verifies the access-level whitelist
// accepts the canonical 0/10/20/30/40/50/60 values and rejects every other
// integer, including negative and out-of-range values.
func TestValidGitLabRoleAccessLevelDirect(t *testing.T) {
	cases := []struct {
		name   string
		value  int
		wantOK bool
	}{
		{"no_access", 0, true},
		{"guest", 10, true},
		{"reporter", 20, true},
		{"developer", 30, true},
		{"maintainer", 40, true},
		{"owner", 50, true},
		{"admin", 60, true},
		{"one", 1, false},
		{"minimal_access_5", 5, false},
		{"planner_15", 15, false},
		{"between_roles_25", 25, false},
		{"above_admin_70", 70, false},
		{"hundred", 100, false},
		{"negative_one", -1, false},
		{"negative_ten", -10, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := validGitLabRoleAccessLevel(tc.value)
			if ok != tc.wantOK {
				t.Errorf("validGitLabRoleAccessLevel(%d) ok = %v, want %v", tc.value, ok, tc.wantOK)
			}
			if ok && got != tc.value {
				t.Errorf("validGitLabRoleAccessLevel(%d) = %d, want %d", tc.value, got, tc.value)
			}
		})
	}
}

// TestValidGitLabRoleAccessLevelInt64Direct verifies the int64 variant accepts
// the canonical access levels and rejects everything else, out-of-int-range
// and negative values included.
func TestValidGitLabRoleAccessLevelInt64Direct(t *testing.T) {
	accepted := []struct {
		name  string
		value int64
	}{
		{"no_access", 0},
		{"guest", 10},
		{"reporter", 20},
		{"developer", 30},
		{"maintainer", 40},
		{"owner", 50},
		{"admin", 60},
	}
	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := validGitLabRoleAccessLevelInt64(tc.value); !ok || got != int(tc.value) {
				t.Errorf("validGitLabRoleAccessLevelInt64(%d) = %d/%v, want %d/true", tc.value, got, ok, tc.value)
			}
		})
	}
	rejected := []struct {
		name  string
		value int64
	}{
		{"negative", -1},
		{"minimal_access_5", 5},
		{"above_admin_70", 70},
		{"two_pow_40", 1 << 40},
		{"two_pow_60", 1 << 60},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := validGitLabRoleAccessLevelInt64(tc.value); ok {
				t.Errorf("validGitLabRoleAccessLevelInt64(%d) ok = true, want false", tc.value)
			}
		})
	}
}

// TestValidGitLabRoleAccessLevelFloat64Direct verifies the float64 variant
// only accepts whole-number values in the canonical set.
func TestValidGitLabRoleAccessLevelFloat64Direct(t *testing.T) {
	accepted := []struct {
		name  string
		value float64
	}{
		{"no_access", 0},
		{"guest", 10},
		{"reporter", 20},
		{"developer", 30},
		{"maintainer", 40},
		{"owner", 50},
		{"admin", 60},
	}
	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := validGitLabRoleAccessLevelFloat64(tc.value); !ok || got != int(tc.value) {
				t.Errorf("validGitLabRoleAccessLevelFloat64(%v) = %d/%v, want %d/true", tc.value, got, ok, int(tc.value))
			}
		})
	}
	rejected := []struct {
		name  string
		value float64
	}{
		{"fractional", 1.5},
		{"minimal_access_5", 5},
		{"above_admin_70", 70},
		{"negative", -10},
		{"developer_plus_two_pow_32", 1<<32 + 30},
		{"above_max_int64", 1e19},
		{"almost_developer", 30.000001},
		{"negative_infinity", math.Inf(-1)},
		{"nan", math.NaN()},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := validGitLabRoleAccessLevelFloat64(tc.value); ok {
				t.Errorf("validGitLabRoleAccessLevelFloat64(%v) ok = true, want false", tc.value)
			}
		})
	}
}

// TestNumericRoleAccessLevel verifies the type-switch dispatch accepts
// int, int64, and float64 numeric types and rejects everything else.
//
// The three numeric arms are not equivalent: int64 and float64 delegate to
// validGitLabRoleAccessLevel{Int64,Float64}, so the canonical access-level
// whitelist is enforced here for those two, while a plain int is narrowed and
// returned unchecked. The out-of-range assertions below cover only the
// validating arms for that reason.
func TestNumericRoleAccessLevel(t *testing.T) {
	if got, ok := numericRoleAccessLevel(int(30)); !ok || got != 30 {
		t.Errorf("numericRoleAccessLevel(int 30) = %d/%v, want 30/true", got, ok)
	}
	if got, ok := numericRoleAccessLevel(int64(40)); !ok || got != 40 {
		t.Errorf("numericRoleAccessLevel(int64 40) = %d/%v, want 40/true", got, ok)
	}
	if got, ok := numericRoleAccessLevel(float64(50)); !ok || got != 50 {
		t.Errorf("numericRoleAccessLevel(float64 50) = %d/%v, want 50/true", got, ok)
	}
	// int64 and float64 variants enforce the canonical access-level
	// whitelist, so out-of-range values are rejected at this layer.
	if _, ok := numericRoleAccessLevel(int64(70)); ok {
		t.Error("numericRoleAccessLevel(int64 70) ok = true, want false")
	}
	if _, ok := numericRoleAccessLevel(float64(70)); ok {
		t.Error("numericRoleAccessLevel(float64 70) ok = true, want false")
	}
	nonNumeric := []struct {
		name  string
		value any
	}{
		{"numeric_string", "30"},
		{"bool", true},
		{"nil", nil},
	}
	for _, tc := range nonNumeric {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := numericRoleAccessLevel(tc.value); ok {
				t.Errorf("numericRoleAccessLevel(%T %v) ok = true, want false", tc.value, tc.value)
			}
		})
	}
}

// TestAppendNormalizedRouteStringsDirect verifies the route-string
// helper dedupes, lowercases, trims whitespace, drops empty entries,
// and returns nil when nothing remains.
func TestAppendNormalizedRouteStringsDirect(t *testing.T) {
	got := appendNormalizedRouteStrings([]string{"  LIST ", "list"}, "GET", "post", " Post ")
	want := []string{"list", "get", "post"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}

	if isNil := appendNormalizedRouteStrings(nil); isNil != nil {
		t.Errorf("appendNormalizedRouteStrings(no values) = %v, want nil", isNil)
	}
	if isNil := appendNormalizedRouteStrings([]string{" "}); isNil != nil {
		t.Errorf("appendNormalizedRouteStrings(only whitespace) = %v, want nil", isNil)
	}
	if isNil := appendNormalizedRouteStrings([]string{}, "  ", "  "); isNil != nil {
		t.Errorf("appendNormalizedRouteStrings(only blank values) = %v, want nil", isNil)
	}
}

// TestCoercePaginationBooleanDirect verifies the boolean→page-size
// coercion handles page=1, others=100, non-bool, and unsupported
// parameter names.
func TestCoercePaginationBooleanDirect(t *testing.T) {
	intType := reflect.TypeFor[int]()

	// name == "page" → 1
	got, ok := coercePaginationBoolean("page", true, intType)
	if !ok || got != 1 {
		t.Errorf("coercePaginationBoolean(page, true) = %v/%v, want 1/true", got, ok)
	}

	// name in {first,last,per_page} → 100
	for _, name := range []string{"first", "last", "per_page"} {
		t.Run(name, func(t *testing.T) {
			got, ok = coercePaginationBoolean(name, true, intType)
			if !ok || got != 100 {
				t.Errorf("coercePaginationBoolean(%s, true) = %v/%v, want 100/true", name, got, ok)
			}
		})
	}

	// bool false → unchanged
	got, ok = coercePaginationBoolean("page", false, intType)
	if ok || got != false {
		t.Errorf("coercePaginationBoolean(page, false) = %v/%v, want false/false", got, ok)
	}

	// non-bool value → unchanged
	got, ok = coercePaginationBoolean("page", 5, intType)
	if ok || got != 5 {
		t.Errorf("coercePaginationBoolean(page, 5) = %v/%v, want 5/false", got, ok)
	}

	// unsupported param name → unchanged
	got, ok = coercePaginationBoolean("name", true, intType)
	if ok || got != true {
		t.Errorf("coercePaginationBoolean(name, true) = %v/%v, want true/false", got, ok)
	}

	// non-numeric target kind → unchanged
	stringType := reflect.TypeFor[string]()
	got, ok = coercePaginationBoolean("page", true, stringType)
	if ok || got != true {
		t.Errorf("coercePaginationBoolean(page, true, string) = %v/%v, want true/false", got, ok)
	}
}

// TestNormalizeAccessLevelScalarDirect verifies the access-level scalar
// normalizer coerces string role names to int, leaves unsupported names
// and non-access-level params untouched, and respects the target kind.
func TestNormalizeAccessLevelScalarDirect(t *testing.T) {
	intType := reflect.TypeFor[int]()
	stringType := reflect.TypeFor[string]()

	got, ok := normalizeAccessLevelScalar("push_access_level", "maintainer", intType)
	if !ok || got != 40 {
		t.Errorf("normalizeAccessLevelScalar(maintainer) = %v/%v, want 40/true", got, ok)
	}

	// name does not look like an access level → unchanged
	got, ok = normalizeAccessLevelScalar("title", "maintainer", intType)
	if ok || got != "maintainer" {
		t.Errorf("normalizeAccessLevelScalar(title) = %v/%v, want maintainer/false", got, ok)
	}

	// target kind is not numeric → unchanged
	got, ok = normalizeAccessLevelScalar("push_access_level", "maintainer", stringType)
	if ok || got != "maintainer" {
		t.Errorf("normalizeAccessLevelScalar(string target) = %v/%v, want maintainer/false", got, ok)
	}

	// pointer to int → still works
	got, ok = normalizeAccessLevelScalar("access_level", "owner", reflect.TypeFor[*int]())
	if !ok || got != 50 {
		t.Errorf("normalizeAccessLevelScalar(*int) = %v/%v, want 50/true", got, ok)
	}

	// unknown role name → unchanged
	got, ok = normalizeAccessLevelScalar("access_level", "wizard", intType)
	if ok || got != "wizard" {
		t.Errorf("normalizeAccessLevelScalar(wizard) = %v/%v, want wizard/false", got, ok)
	}
}

// TestIsStringSliceTypeAndIsStringTypeDirect verify the pointer-aware
// reflection helpers across a representative set of Go types.
func TestIsStringSliceTypeAndIsStringTypeDirect(t *testing.T) {
	cases := []struct {
		name     string
		typ      reflect.Type
		isString bool
		isSlice  bool
	}{
		{"string", reflect.TypeFor[string](), true, false},
		{"*string", reflect.TypeFor[*string](), true, false},
		{"[]string", reflect.TypeFor[[]string](), false, true},
		{"[]int", reflect.TypeFor[[]int](), false, false},
		{"int", reflect.TypeFor[int](), false, false},
		{"bool", reflect.TypeFor[bool](), false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isStringType(tc.typ); got != tc.isString {
				t.Errorf("%s: isStringType = %v, want %v", tc.name, got, tc.isString)
			}
			if got := isStringSliceType(tc.typ); got != tc.isSlice {
				t.Errorf("%s: isStringSliceType = %v, want %v", tc.name, got, tc.isSlice)
			}
		})
	}
}

// TestCoerceStructuredValue_MapWithAccessLevelKey verifies the helper
// wraps a map containing the access_level key into a single-element slice.
func TestCoerceStructuredValue_MapWithAccessLevelKey(t *testing.T) {
	sliceType := reflect.TypeFor[[]accessLevelEntryInput]()
	value, ok := coerceStructuredValue("access_level", map[string]any{"access_level": 30}, sliceType)
	if !ok {
		t.Fatal("coerceStructuredValue(map) = false, want true")
	}
	gotSlice, isSlice := value.([]any)
	if !isSlice || len(gotSlice) != 1 {
		t.Fatalf("value = %v (type %T), want []any with 1 entry", value, value)
	}
}

// TestCoerceStructuredValue_MapWithoutAccessLevelKeyIsStillWrapped verifies
// the helper wraps any map input regardless of the keys it carries.
func TestCoerceStructuredValue_MapWithoutAccessLevelKeyIsStillWrapped(t *testing.T) {
	sliceType := reflect.TypeFor[[]accessLevelEntryInput]()
	value, ok := coerceStructuredValue("access_level", map[string]any{"name": "x"}, sliceType)
	if !ok {
		t.Fatal("coerceStructuredValue(map) = false, want true (map always wrapped)")
	}
	wrapped2, isSlice := value.([]any)
	if !isSlice || len(wrapped2) != 1 {
		t.Errorf("value = %v, want []any with 1 entry", value)
	}
}

// TestCoerceStructuredValue_ScalarAccessLevelString verifies a scalar role
// string is wrapped into a single-element slice keyed by access_level.
func TestCoerceStructuredValue_ScalarAccessLevelString(t *testing.T) {
	sliceType := reflect.TypeFor[[]accessLevelEntryInput]()
	value, ok := coerceStructuredValue("access_level", "maintainer", sliceType)
	if !ok {
		t.Fatal("coerceStructuredValue(maintainer) = false, want true")
	}
	wrapped, isSlice := value.([]any)
	if !isSlice || len(wrapped) != 1 {
		t.Fatalf("value = %v (type %T), want []any with 1 entry", value, value)
	}
	m, isMap := wrapped[0].(map[string]any)
	if !isMap || m["access_level"] != 40 {
		t.Errorf("wrapped[0] = %v, want {access_level: 40}", wrapped[0])
	}
}

// TestCoerceStructuredValue_SliceWithMixedRoleStringsAndMaps verifies a
// []any input containing role strings and a map is coerced element-wise.
func TestCoerceStructuredValue_SliceWithMixedRoleStringsAndMaps(t *testing.T) {
	sliceType := reflect.TypeFor[[]accessLevelEntryInput]()
	items := []any{"developer", map[string]any{"access_level": 60}}
	value, ok := coerceStructuredValue("access_level", items, sliceType)
	if !ok {
		t.Fatal("coerceStructuredValue([]any) = false, want true")
	}
	updated, isSlice := value.([]any)
	if !isSlice || len(updated) != 2 {
		t.Fatalf("value = %v, want []any with 2 entries", value)
	}
	first, isMap := updated[0].(map[string]any)
	if !isMap || first["access_level"] != 30 {
		t.Errorf("updated[0] = %v, want {access_level: 30}", updated[0])
	}
	if !reflect.DeepEqual(updated[1], items[1]) {
		t.Errorf("updated[1] = %v, want unchanged %v", updated[1], items[1])
	}
}

// TestCoerceStructuredValue_NonSliceTargetFallsThrough verifies the helper
// returns the input unchanged when the target type is not a slice.
func TestCoerceStructuredValue_NonSliceTargetFallsThrough(t *testing.T) {
	intType := reflect.TypeFor[int]()
	value, ok := coerceStructuredValue("title", "hello", intType)
	if ok || value != "hello" {
		t.Errorf("coerceStructuredValue(title) = %v/%v, want hello/false", value, ok)
	}
}

// TestCoerceStructuredValue_SliceWithNonStructElemUnchanged verifies the
// helper leaves the input unchanged when the slice element is not a struct.
func TestCoerceStructuredValue_SliceWithNonStructElemUnchanged(t *testing.T) {
	stringSliceType := reflect.TypeFor[[]string]()
	value, ok := coerceStructuredValue("access_level", "maintainer", stringSliceType)
	if ok {
		t.Errorf("coerceStructuredValue(non-struct slice) = %v/true, want false", value)
	}
}

// TestCoerceSingleStringSlicesDirect verifies the string→[]string
// promotion helper returns the input unchanged when the target type
// has no fields, when a value is not a string, and when the field is
// not a string slice type.
func TestCoerceSingleStringSlicesDirect(t *testing.T) {
	intType := reflect.TypeFor[int]()
	sliceStructType := reflect.TypeOf(struct {
		Labels []string `json:"labels"`
	}{})

	// non-struct target → unchanged
	params := map[string]any{"labels": "bug"}
	if got := coerceSingleStringSlices(params, intType); !reflect.DeepEqual(got, params) {
		t.Errorf("coerceSingleStringSlices(non-struct) = %+v, want %+v", got, params)
	}

	// value is not a string → unchanged
	params = map[string]any{"labels": 42}
	if got := coerceSingleStringSlices(params, sliceStructType); !reflect.DeepEqual(got, params) {
		t.Errorf("coerceSingleStringSlices(non-string value) = %+v, want %+v", got, params)
	}

	// happy path → wrapped as single-element slice
	params = map[string]any{"labels": "bug"}
	got := coerceSingleStringSlices(params, sliceStructType)
	if list, ok := got["labels"].([]string); !ok || len(list) != 1 || list[0] != "bug" {
		t.Errorf("labels = %v, want [bug]", got["labels"])
	}
}

// TestCoerceStringListParamsDirect verifies the comma-separated
// string helper for the labels-style field family.
func TestCoerceStringListParamsDirect(t *testing.T) {
	intType := reflect.TypeFor[int]()

	// non-struct target → unchanged
	params := map[string]any{"labels": "bug,feature"}
	if got := coerceStringListParams(params, intType); !reflect.DeepEqual(got, params) {
		t.Errorf("coerceStringListParams(non-struct) = %+v, want %+v", got, params)
	}

	// happy path → joined as single CSV string
	type labelsInput struct {
		Labels string `json:"labels"`
	}
	labelsType := reflect.TypeFor[labelsInput]()
	params = map[string]any{"labels": []string{"bug", "feature"}}
	got := coerceStringListParams(params, labelsType)
	if got["labels"] != "bug,feature" {
		t.Errorf("labels = %v, want bug,feature", got["labels"])
	}
}

// TestCoerceStringIDNumbersDirect verifies the numeric→string coercion
// for the id/_id/_iid parameter family.
func TestCoerceStringIDNumbersDirect(t *testing.T) {
	intType := reflect.TypeFor[int]()

	// non-struct target → unchanged
	params := map[string]any{"id": 42}
	if got := coerceStringIDNumbers(params, intType); !reflect.DeepEqual(got, params) {
		t.Errorf("coerceStringIDNumbers(non-struct) = %+v, want %+v", got, params)
	}

	// happy path → string conversion
	type idInput struct {
		ID int `json:"id"`
	}
	idType := reflect.TypeFor[idInput]()
	_ = idType
	// the target must be a string field for the coercion to apply
	type stringIDInput struct {
		ID string `json:"id"`
	}
	stringIDType := reflect.TypeFor[stringIDInput]()
	params = map[string]any{"id": 42}
	got := coerceStringIDNumbers(params, stringIDType)
	if got["id"] != "42" {
		t.Errorf("id = %v, want 42", got["id"])
	}
}

// TestCoerceNumericParamsDirect verifies the numeric coercion for the
// standard integer/float parameter shapes, including the empty-fields
// early return.
func TestCoerceNumericParamsDirect(t *testing.T) {
	intType := reflect.TypeFor[int]()

	// non-struct target → unchanged
	params := map[string]any{"count": "5"}
	got, err := coerceNumericParams(params, intType)
	if err != nil {
		t.Errorf("coerceNumericParams(non-struct) error = %v, want nil", err)
	}
	if !reflect.DeepEqual(got, params) {
		t.Errorf("coerceNumericParams(non-struct) = %+v, want %+v", got, params)
	}
}

// coercedInput is a struct target carrying one field of every shape the
// struct-led coercers rewrite, two of each where a coercer clones the params
// on its first rewrite, so the second rewrite is the one that finds the clone
// already made.
type coercedInput struct {
	Tags         []string `json:"tags"`
	Scopes       []string `json:"scopes"`
	Labels       string   `json:"labels"`
	AddLabels    string   `json:"add_labels"`
	RemoveLabels []string `json:"remove_labels"`
	ProjectID    string   `json:"project_id"`
	IID          string   `json:"iid"`
	Count        int      `json:"count"`
	Weight       float64  `json:"weight"`
}

// TestStructParamCoercers_RewriteEveryMatchingValue verifies each struct-led
// coercer rewrites every value it matches and nothing else: two values in one
// call, a comma field whose Go type is a list and so is left alone, a label
// value already in its comma form, and iid, the one id spelling no suffix
// rule catches.
func TestStructParamCoercers_RewriteEveryMatchingValue(t *testing.T) {
	target := reflect.TypeFor[coercedInput]()
	for _, testCase := range []struct {
		name   string
		coerce func(map[string]any) (map[string]any, error)
		params map[string]any
		want   map[string]any
	}{
		{
			name:   "single strings for two string slices",
			coerce: func(p map[string]any) (map[string]any, error) { return coerceSingleStringSlices(p, target), nil },
			params: map[string]any{"tags": "a", "scopes": "b"},
			want:   map[string]any{"tags": []string{"a"}, "scopes": []string{"b"}},
		},
		{
			name:   "label lists for two comma fields, not for a list field",
			coerce: func(p map[string]any) (map[string]any, error) { return coerceStringListParams(p, target), nil },
			params: map[string]any{"labels": []any{"a", "b"}, "add_labels": []string{"c"}, "remove_labels": []any{"x"}},
			want:   map[string]any{"labels": "a,b", "add_labels": "c", "remove_labels": []any{"x"}},
		},
		{
			name:   "a label string already in its comma form",
			coerce: func(p map[string]any) (map[string]any, error) { return coerceStringListParams(p, target), nil },
			params: map[string]any{"labels": "a,b"},
			want:   map[string]any{"labels": "a,b"},
		},
		{
			name:   "numbers for two string ids, iid among them",
			coerce: func(p map[string]any) (map[string]any, error) { return coerceStringIDNumbers(p, target), nil },
			params: map[string]any{"project_id": float64(42), "iid": float64(7)},
			want:   map[string]any{"project_id": "42", "iid": "7"},
		},
		{
			name:   "two numeric strings",
			coerce: func(p map[string]any) (map[string]any, error) { return coerceNumericParams(p, target) },
			params: map[string]any{"count": "3", "weight": "2.5"},
			want:   map[string]any{"count": int64(3), "weight": 2.5},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := testCase.coerce(testCase.params)
			if err != nil || !reflect.DeepEqual(got, testCase.want) {
				t.Errorf("coerce(%#v) = %#v, %v; want %#v", testCase.params, got, err, testCase.want)
			}
		})
	}
}

// TestCoerceValueForTargetType_EveryNumericKind verifies a numeric string is
// coerced for a field of every integer and float kind, each landing in the
// widest type of its family, which is what encoding/json then narrows.
func TestCoerceValueForTargetType_EveryNumericKind(t *testing.T) {
	for _, testCase := range []struct {
		target reflect.Type
		want   any
	}{
		{reflect.TypeFor[int](), int64(5)},
		{reflect.TypeFor[int8](), int64(5)},
		{reflect.TypeFor[int16](), int64(5)},
		{reflect.TypeFor[int32](), int64(5)},
		{reflect.TypeFor[int64](), int64(5)},
		{reflect.TypeFor[uint](), uint64(5)},
		{reflect.TypeFor[uint8](), uint64(5)},
		{reflect.TypeFor[uint16](), uint64(5)},
		{reflect.TypeFor[uint32](), uint64(5)},
		{reflect.TypeFor[uint64](), uint64(5)},
		{reflect.TypeFor[float32](), float64(5)},
		{reflect.TypeFor[float64](), float64(5)},
	} {
		t.Run(testCase.target.String(), func(t *testing.T) {
			coerced, changed, err := coerceValueForTargetType("n", "5", testCase.target)
			if err != nil || !changed || coerced != testCase.want {
				t.Errorf("coerceValueForTargetType(%s) = %#v, %v, %v; want %#v, true, nil",
					testCase.target, coerced, changed, err, testCase.want)
			}
		})
	}
}

// TestIsNumericKind_EveryKind verifies each of the twelve numeric kinds is
// numeric and that a kind outside them is not.
func TestIsNumericKind_EveryKind(t *testing.T) {
	for _, kind := range []reflect.Kind{
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64,
	} {
		t.Run(kind.String(), func(t *testing.T) {
			if !isNumericKind(kind) {
				t.Errorf("isNumericKind(%s) = false, want true", kind)
			}
		})
	}
	if isNumericKind(reflect.String) {
		t.Error("isNumericKind(string) = true, want false")
	}
}

// TestValueMatchesDeclaredType_EveryIntegerType verifies a value of each Go
// integer type is taken as already matching an integer property, so none of
// them is rewritten.
func TestValueMatchesDeclaredType_EveryIntegerType(t *testing.T) {
	integer := map[string]any{"type": "integer"}
	for _, value := range []any{
		int(1), int8(1), int16(1), int32(1), int64(1),
		uint(1), uint8(1), uint16(1), uint32(1), uint64(1),
	} {
		t.Run(fmt.Sprintf("%T", value), func(t *testing.T) {
			if !valueMatchesDeclaredType(value, integer) {
				t.Errorf("valueMatchesDeclaredType(%T) = false, want true", value)
			}
		})
	}
}

// TestIntegerParsers_RefuseBelowInt64 verifies a whole number below the int64
// range is refused rather than wrapped, by the float path and the string path
// alike.
func TestIntegerParsers_RefuseBelowInt64(t *testing.T) {
	if text, ok := integerFloatString(-1e19); ok || text != "" {
		t.Errorf("integerFloatString(-1e19) = %q, %v; want \"\", false", text, ok)
	}
	if got, err := integerFromString("-1e19"); err == nil {
		t.Errorf("integerFromString(-1e19) = %d, nil; want an error", got)
	}
}

// TestIsCommaStringParam_EveryName verifies the three label parameters are
// the comma-joined ones and another name is not.
func TestIsCommaStringParam_EveryName(t *testing.T) {
	for _, name := range []string{"labels", "add_labels", "remove_labels"} {
		t.Run(name, func(t *testing.T) {
			if !isCommaStringParam(name) {
				t.Errorf("isCommaStringParam(%q) = false, want true", name)
			}
		})
	}
	if isCommaStringParam("assignees") {
		t.Error("isCommaStringParam(assignees) = true, want false")
	}
}

// TestSchemaParamCoercers_RewriteEveryMatchingValue verifies the schema-led
// coercers the way the struct-led ones are verified above: two rewrites in
// one call, a value already in its target form, an array property whose items
// declare no type, number items, and an integer array one of whose items
// already fits.
func TestSchemaParamCoercers_RewriteEveryMatchingValue(t *testing.T) {
	stringArray := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	for _, testCase := range []struct {
		name   string
		schema map[string]any
		params map[string]any
		want   map[string]any
	}{
		{
			name:   "single strings for two string arrays",
			schema: map[string]any{"properties": map[string]any{"tags": stringArray, "scopes": stringArray}},
			params: map[string]any{"tags": "a", "scopes": "b"},
			want:   map[string]any{"tags": []string{"a"}, "scopes": []string{"b"}},
		},
		{
			name:   "label lists for two comma properties",
			schema: testActionSpecSchema("labels", "add_labels"),
			params: map[string]any{"labels": []any{"a"}, "add_labels": []any{"b", "c"}},
			want:   map[string]any{"labels": "a", "add_labels": "b,c"},
		},
		{
			name:   "a label string already in its comma form",
			schema: testActionSpecSchema("labels"),
			params: map[string]any{"labels": "a,b"},
			want:   map[string]any{"labels": "a,b"},
		},
		{
			name:   "an array whose items declare nothing",
			schema: map[string]any{"properties": map[string]any{"ids": map[string]any{"type": "array"}}},
			params: map[string]any{"ids": []any{"1"}},
			want:   map[string]any{"ids": []any{"1"}},
		},
		{
			name:   "number items",
			schema: map[string]any{"properties": map[string]any{"weights": map[string]any{"type": "array", "items": map[string]any{"type": "number"}}}},
			params: map[string]any{"weights": []any{"2.5"}},
			want:   map[string]any{"weights": []any{2.5}},
		},
		{
			name:   "integer items the first of which already fits",
			schema: map[string]any{"properties": map[string]any{"ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}}}},
			params: map[string]any{"ids": []any{float64(2), "1"}},
			want:   map[string]any{"ids": []any{float64(2), int64(1)}},
		},
		{
			name:   "a number property given something that is not text",
			schema: map[string]any{"properties": map[string]any{"weight": map[string]any{"type": "number"}}},
			params: map[string]any{"weight": true},
			want:   map[string]any{"weight": true},
		},
		{
			name:   "a string id given something that is not a number",
			schema: testActionSpecSchema("project_id"),
			params: map[string]any{"project_id": true},
			want:   map[string]any{"project_id": true},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := NormalizeParamAliasesForSchema(testCase.params, testCase.schema); !reflect.DeepEqual(got, testCase.want) {
				t.Errorf("NormalizeParamAliasesForSchema() = %#v, want %#v", got, testCase.want)
			}
		})
	}
}

// TestCoerceUnsignedIntegerValueDirect verifies the unsigned-integer
// coercion helper returns the input unchanged for non-string values.
func TestCoerceUnsignedIntegerValueDirect(t *testing.T) {
	// non-string value → unchanged
	value, changed, err := coerceUnsignedIntegerValue("count", 42)
	if err != nil || changed || value != 42 {
		t.Errorf("coerceUnsignedIntegerValue(int) = %v/%v/%v, want 42/false/nil", value, changed, err)
	}
}

// TestCoerceFloatValueDirect verifies the float coercion helper
// returns the input unchanged for non-string values.
func TestCoerceFloatValueDirect(t *testing.T) {
	// non-string value → unchanged
	value, changed, err := coerceFloatValue("weight", 3.14)
	if err != nil || changed || value != 3.14 {
		t.Errorf("coerceFloatValue(float) = %v/%v/%v, want 3.14/false/nil", value, changed, err)
	}
}

// TestCoerceSliceValueForTargetTypeDirect verifies the slice element
// coercion helper, including the non-numeric-element early return.
func TestCoerceSliceValueForTargetTypeDirect(t *testing.T) {
	stringType := reflect.TypeFor[string]()

	// non-numeric elem → unchanged
	value, changed, err := coerceSliceValueForTargetType("ids", []string{"a", "b"}, stringType)
	if err != nil || changed {
		t.Errorf("coerceSliceValueForTargetType(string elem) = %v/%v/%v, want no-op", value, changed, err)
	}
}

// TestCoerceSchemaParamTypesDirect verifies the schema-aware coercion
// returns the input unchanged for schemas without a "properties" map.
func TestCoerceSchemaParamTypesDirect(t *testing.T) {
	params := map[string]any{"id": 1}
	if got := coerceSchemaParamTypes(params, map[string]any{}); !reflect.DeepEqual(got, params) {
		t.Errorf("coerceSchemaParamTypes(no props) = %+v, want %+v", got, params)
	}
}

// TestCoerceSchemaArrayValueDirect verifies the array-value coercion
// returns the input unchanged for properties that are not "array" typed.
func TestCoerceSchemaArrayValueDirect(t *testing.T) {
	params := []string{"1", "2"}
	got, changed := coerceSchemaArrayValue(params, map[string]any{"type": "string"})
	if changed || !reflect.DeepEqual(got, params) {
		t.Errorf("coerceSchemaArrayValue(non-array) = %v/%v, want %+v/false", got, changed, params)
	}
}

// TestStringListToCSVDirect verifies the string-list→CSV helper
// rejects unsupported input types and joins homogeneous string slices.
func TestStringListToCSVDirect(t *testing.T) {
	// non-slice input → empty
	if csv, ok := stringListToCSV("not-a-list"); ok || csv != "" {
		t.Errorf("stringListToCSV(string) = %q/%v, want empty/false", csv, ok)
	}
	// []any with non-string entry → empty
	if csv, ok := stringListToCSV([]any{"a", 2}); ok || csv != "" {
		t.Errorf("stringListToCSV(mixed) = %q/%v, want empty/false", csv, ok)
	}
	// []any with all strings → joined CSV
	if csv, ok := stringListToCSV([]any{"a", "b"}); !ok || csv != "a,b" {
		t.Errorf("stringListToCSV([]any) = %q/%v, want a,b/true", csv, ok)
	}
	// []string → joined CSV (concrete slice type)
	if csv, ok := stringListToCSV([]string{"a", "b"}); !ok || csv != "a,b" {
		t.Errorf("stringListToCSV([]string) = %q/%v, want a,b/true", csv, ok)
	}
}

// TestCoerceSingleStringArraysForSchemaDirect verifies the
// schema-aware single-string→[]string coercion falls through for
// non-array properties.
func TestCoerceSingleStringArraysForSchemaDirect(t *testing.T) {
	params := map[string]any{"name": "alice"}
	schema := map[string]any{
		"properties": map[string]any{
			"name": map[string]any{"type": "string"},
		},
	}
	if got := coerceSingleStringArraysForSchema(params, schema); !reflect.DeepEqual(got, params) {
		t.Errorf("coerceSingleStringArraysForSchema(non-array) = %+v, want %+v", got, params)
	}
}

// TestValidateMetaToolParamsDirect verifies the meta-tool input
// validator returns the "params is required" error for nil params
// with a non-empty required-params list.
func TestValidateMetaToolParamsDirect(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"project_id": map[string]any{"type": "string"},
		},
		"required": []any{"project_id"},
	}
	route := ActionRoute{InputSchema: schema}
	input := &MetaToolInput{Action: "get_project", Params: nil}

	result := validateMetaToolParams("tool", route, input)
	if result == nil {
		t.Fatal("validateMetaToolParams(nil params, required present) = nil, want error result")
	}
	if !result.IsError {
		t.Errorf("result.IsError = false, want true")
	}
}

// TestValidateMetaToolParamsMissingRequiredDirect covers the branch that
// fires when Params is provided but is missing required fields and does not
// contain unknown names (so the unknown-name short-circuit does not apply).
func TestValidateMetaToolParamsMissingRequiredDirect(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"project_id": map[string]any{"type": "string"},
		},
		"required": []any{"project_id"},
	}
	route := ActionRoute{InputSchema: schema}
	input := &MetaToolInput{Action: "get_project", Params: map[string]any{}}

	result := validateMetaToolParams("tool", route, input)
	if result == nil {
		t.Fatal("validateMetaToolParams(missing required) = nil, want error result")
	}
	if !result.IsError {
		t.Errorf("result.IsError = false, want true")
	}
}

// TestValidateMetaToolParams_MissingRequiredBesideAnUnknownName_IsLeftToTheHandler
// verifies a params object that misses a required name and also carries a
// name the schema does not know is not refused as missing: the caller has most
// likely put the value under another spelling, which the alias normalization
// and the handler's own decoding are there to answer.
func TestValidateMetaToolParams_MissingRequiredBesideAnUnknownName_IsLeftToTheHandler(t *testing.T) {
	route := ActionRoute{InputSchema: map[string]any{
		"properties": map[string]any{"project_id": map[string]any{"type": "string"}},
		"required":   []any{"project_id"},
	}}
	input := &MetaToolInput{Action: "get_project", Params: map[string]any{"project": "a/b"}}
	if result := validateMetaToolParams("tool", route, input); result != nil {
		t.Errorf("validateMetaToolParams() = %+v, want nil", result)
	}
}

// TestRequiredParamNames_KeepsOnlyNamedEntries verifies the required list is
// read in both shapes a schema carries it in, with an empty name or a
// non-string entry skipped, and that a required value of any other shape
// names nothing.
func TestRequiredParamNames_KeepsOnlyNamedEntries(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		required any
		want     []string
	}{
		{name: "list of any", required: []any{"b", "", 7, "a"}, want: []string{"a", "b"}},
		{name: "list of strings", required: []string{"b", "", "a"}, want: []string{"a", "b"}},
		{name: "a single string", required: "a", want: nil},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := requiredParamNames(map[string]any{"required": testCase.required}); !reflect.DeepEqual(got, testCase.want) {
				t.Errorf("requiredParamNames() = %#v, want %#v", got, testCase.want)
			}
		})
	}
}

// TestMetaToolParameterGuidanceSummary_RendersEachFacetOnItsOwn verifies a
// guidance entry carrying only a value source, or only common confusions, is
// still listed, and is written without the semantic role it does not have.
func TestMetaToolParameterGuidanceSummary_RendersEachFacetOnItsOwn(t *testing.T) {
	routes := ActionMap{
		"do_thing": {
			ParameterGuidance: map[string]ParameterGuidance{
				"source_only":    {ValueSource: "project.list"},
				"confusion_only": {CommonConfusions: []string{"project_path"}},
			},
		},
	}
	got := metaToolParameterGuidanceSummary(routes, []string{"do_thing"})
	for _, want := range []string{
		"- do_thing.confusion_only. Avoid: project_path",
		"- do_thing.source_only. Source: project.list",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("summary = %q, want a line %q", got, want)
			}
		})
	}
}

// TestBuildMetaActionDefinitions_CompactNilInputSchema_FallsBackToOpenObject
// verifies the compact mode leaves a route with no InputSchema to a
// permissive object, and that a destructive one keeps its confirm property
// there, since that is the one place a client without elicitation can confirm
// it.
func TestBuildMetaActionDefinitions_CompactNilInputSchema_FallsBackToOpenObject(t *testing.T) {
	routes := ActionMap{"act": {}, "drop": {Destructive: true}}
	envelope := map[string]any{"$defs": buildMetaActionDefinitions(routes, []string{"act", "drop"}, true)}
	params := metaDefinition(t, envelope, "act")
	if want := map[string]any{"type": "object", "additionalProperties": true}; !reflect.DeepEqual(params, want) {
		t.Errorf("params = %#v, want %#v", params, want)
	}
	destructive := metaDefinition(t, envelope, "drop")
	want := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"confirm": map[string]any{"type": "boolean"}},
		"additionalProperties": true,
	}
	if !reflect.DeepEqual(destructive, want) {
		t.Errorf("destructive params = %#v, want %#v", destructive, want)
	}
}

// TestCompactParamsSchema_PropertyWithoutType_KeepsNoType verifies a property
// that declares no type is compacted to an entry without one, rather than
// being given a type it never had.
func TestCompactParamsSchema_PropertyWithoutType_KeepsNoType(t *testing.T) {
	got := compactParamsSchema(map[string]any{"properties": map[string]any{
		"anything": map[string]any{"description": "any value"},
	}})
	props, _ := got["properties"].(map[string]any)
	if entry := props["anything"]; !reflect.DeepEqual(entry, map[string]any{}) {
		t.Errorf("anything = %#v, want an empty entry", entry)
	}
}

// TestMetaToolParameterGuidanceSummaryEmptyItem verifies the
// parameter-guidance renderer skips entries that carry no semantic
// role, value source, or common confusions — even when the parent
// action has a non-empty ParameterGuidance map.
func TestMetaToolParameterGuidanceSummaryEmptyItem(t *testing.T) {
	routes := ActionMap{
		"do_thing": {
			ParameterGuidance: map[string]ParameterGuidance{
				"empty_param": {},
				"described":   {SemanticRole: "scope"},
			},
		},
	}
	got := metaToolParameterGuidanceSummary(routes, []string{"do_thing"})
	if !strings.Contains(got, "do_thing.described") {
		t.Errorf("summary = %q, want to contain 'do_thing.described'", got)
	}
	if strings.Contains(got, "do_thing.empty_param") {
		t.Errorf("summary = %q, must not contain 'do_thing.empty_param'", got)
	}
}

// TestMakeMetaHandler_HandlerErrorDoesNotReflectUpstreamResponseBody verifies
// that the dispatcher bounds whatever error the handler produced, not only the
// errors the wrapping helpers in errors.go built.
//
// A handler is free to wrap a client-go error itself, and several do. For those
// actions nothing between the handler and the SDK ever looked at the body, so
// an nginx page, a WAF block or a captive portal answering between this server
// and GitLab reached the model and the "tool call failed" line whole, carrying
// the operator's internal hostnames and request identifiers.
func TestMakeMetaHandler_HandlerErrorDoesNotReflectUpstreamResponseBody(t *testing.T) {
	glErr := upstreamErrorResponse(t, http.StatusBadGateway)
	routes := ActionMap{
		"list": Route(func(context.Context, map[string]any) (any, error) {
			return nil, fmt.Errorf("list group service accounts: %w", glErr)
		}),
	}
	handler := MakeMetaHandler("test_tool", routes, nil)

	_, _, err := handler(context.Background(), &mcp.CallToolRequest{}, MetaToolInput{Action: "list", Params: map[string]any{}})
	if err == nil {
		t.Fatal("handler error = nil, want the failure the action produced")
	}
	got := err.Error()
	for _, fragment := range []string{upstreamBodySentinel, upstreamBodyMarker, "<html>"} {
		t.Run(fragment, func(t *testing.T) {
			if strings.Contains(got, fragment) {
				t.Errorf("dispatcher error = %q, must not carry the upstream body fragment %q", got, fragment)
			}
		})
	}
	if !strings.Contains(got, "list group service accounts") {
		t.Errorf("dispatcher error = %q, want the handler's own context kept", got)
	}
	if !errors.As(err, new(*gl.ErrorResponse)) {
		t.Errorf("dispatcher error = %q, want the GitLab response still reachable through errors.As", got)
	}
}

// TestActionRouteBindTo_RebuildsTheHandlerForAnotherClient verifies the seam
// a shared catalog rebinds through: a typed route bound to one client runs
// under another after BindTo, the original route is untouched, and a route
// with no binder is returned as it is.
func TestActionRouteBindTo_RebuildsTheHandlerForAnotherClient(t *testing.T) {
	t.Parallel()

	clientA, clientB := &gitlabclient.Client{}, &gitlabclient.Client{}
	var seen *gitlabclient.Client
	record := func(_ context.Context, client *gitlabclient.Client, _ testInput) (string, error) {
		seen = client
		return "ok", nil
	}
	route := RouteAction(clientA, record)
	if _, err := route.Handler(context.Background(), map[string]any{}); err != nil || seen != clientA {
		t.Fatalf("original handler ran under %p with error %v, want client A %p", seen, err, clientA)
	}
	bound := route.BindTo(clientB)
	if _, err := bound.Handler(context.Background(), map[string]any{}); err != nil || seen != clientB {
		t.Fatalf("rebound handler ran under %p with error %v, want client B %p", seen, err, clientB)
	}
	if _, err := route.Handler(context.Background(), map[string]any{}); err != nil || seen != clientA {
		t.Fatalf("BindTo changed the original route: it ran under %p", seen)
	}
	if !sameMap(bound.InputSchema, route.InputSchema) || !sameMap(bound.OutputSchema, route.OutputSchema) {
		t.Fatal("BindTo copied the route's schemas, want them shared")
	}

	plain := Route(func(context.Context, map[string]any) (any, error) { return "plain", nil })
	if unchanged := plain.BindTo(clientB); unchanged.Bind != nil || funcIdentity(unchanged.Handler) != funcIdentity(plain.Handler) {
		t.Fatal("BindTo on a route without a binder did not return it unchanged")
	}
}

// TestActionRouteWrapHandler_KeepsTheDecorationAcrossRebinding verifies a
// decoration applied through WrapHandler survives BindTo, which is what the
// domains' not-found wrappers rely on, and that a route without a binder is
// wrapped in place with its binder left nil.
func TestActionRouteWrapHandler_KeepsTheDecorationAcrossRebinding(t *testing.T) {
	t.Parallel()

	clientA, clientB := &gitlabclient.Client{}, &gitlabclient.Client{}
	var seen *gitlabclient.Client
	record := func(_ context.Context, client *gitlabclient.Client, _ testInput) (string, error) {
		seen = client
		return "ok", nil
	}
	decorate := func(next ActionFunc) ActionFunc {
		return func(ctx context.Context, input map[string]any) (any, error) {
			result, err := next(ctx, input)
			return fmt.Sprintf("decorated %v", result), err
		}
	}
	wrapped := RouteAction(clientA, record).WrapHandler(decorate)
	if result, err := wrapped.Handler(context.Background(), map[string]any{}); err != nil || result != "decorated ok" || seen != clientA {
		t.Fatalf("wrapped handler = %v, %v under %p, want the decoration under client A", result, err, seen)
	}
	rebound := wrapped.BindTo(clientB)
	if result, err := rebound.Handler(context.Background(), map[string]any{}); err != nil || result != "decorated ok" || seen != clientB {
		t.Fatalf("rebound wrapped handler = %v, %v under %p, want the decoration kept under client B", result, err, seen)
	}
	if err := ValidateRouteBinding(rebound); err != nil {
		t.Fatalf("ValidateRouteBinding(rebound wrapped route) = %v, want nil", err)
	}

	plain := Route(func(context.Context, map[string]any) (any, error) { return "plain", nil }).WrapHandler(decorate)
	if plain.Bind != nil {
		t.Fatal("WrapHandler invented a binder for a route that had none")
	}
	if result, _ := plain.Handler(context.Background(), nil); result != "decorated plain" {
		t.Fatalf("wrapped plain handler = %v, want the decoration", result)
	}
}

// TestValidateRouteBinding_RefusesAReplacedHandler verifies the guard: a
// route whose handler was assigned directly, after the constructor set it
// with a binder, is refused, while intact routes, routes with no binder and
// routes with no handler pass.
func TestValidateRouteBinding_RefusesAReplacedHandler(t *testing.T) {
	t.Parallel()

	record := func(_ context.Context, _ *gitlabclient.Client, _ testInput) (string, error) { return "ok", nil }
	intact := RouteAction(nil, record)
	replaced := intact
	replaced.Handler = func(context.Context, map[string]any) (any, error) { return "replaced", nil }
	cases := []struct {
		name    string
		route   ActionRoute
		wantErr bool
	}{
		{name: "intact typed route", route: intact},
		{name: "route with no binder", route: Route(func(context.Context, map[string]any) (any, error) { return "plain", nil })},
		{name: "binder but no handler", route: ActionRoute{Bind: intact.Bind}},
		{name: "handler replaced directly", route: replaced, wantErr: true},
		{name: "handler rebound through the helper", route: intact.WithBoundHandler(nil, intact.Bind)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateRouteBinding(tc.route)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateRouteBinding() = %v, want error %t", err, tc.wantErr)
			}
			if tc.wantErr && !strings.Contains(err.Error(), "WrapHandler") {
				t.Errorf("error = %q, want it to name the helpers to use", err)
			}
		})
	}
	if funcIdentity(nil) != 0 {
		t.Error("funcIdentity(nil) != 0")
	}
}

// TestMetaParamSchemaMode_ReportsTheSelectedMode verifies the reader of the
// package-level mode follows the scoped setter.
func TestMetaParamSchemaMode_ReportsTheSelectedMode(t *testing.T) {
	restore := SetMetaParamSchemaModeScoped(MetaParamSchemaFull)
	defer restore()
	if got := MetaParamSchemaMode(); got != MetaParamSchemaFull {
		t.Errorf("MetaParamSchemaMode() = %q, want %q", got, MetaParamSchemaFull)
	}
}

// namedEmbedInner is embedded under a JSON name by namedEmbedOuter, so its own
// fields are never promoted.
type namedEmbedInner struct {
	Token string `json:"token" jsonschema:"Inner token,required" tier:"ultimate" secret:"true"`
}

// namedEmbedOuter embeds a struct under a JSON name instead of promoting it.
type namedEmbedOuter struct {
	namedEmbedInner `json:"credentials" tier:"premium"`
	Name            string `json:"name" jsonschema:"Name,required"`
}

// TestReflectionHelpers_NamedEmbed_IsAFieldNotAPromotion verifies the four
// reflection walks treat an embedded struct that carries a JSON name as one
// field named by that tag, not as a promotion of the fields inside it. That is
// what encoding/json does, and every one of these walks exists to describe what
// encoding/json will produce: promoting the inner fields would advertise
// parameters the wire never carries at that level, mark the outer field's tier
// with the inner one's, and publish an inner secret or an inner required flag
// under a name the caller cannot send.
func TestReflectionHelpers_NamedEmbed_IsAFieldNotAPromotion(t *testing.T) {
	outer := reflect.TypeFor[namedEmbedOuter]()

	if got := FieldTiers(outer); !reflect.DeepEqual(got, map[string]string{"credentials": "premium"}) {
		t.Errorf("FieldTiers() = %#v, want the embed's own tier under its JSON name", got)
	}
	if tree := secretTree(outer); tree == nil || tree.fields["token"] != nil || tree.fields["credentials"] == nil || tree.fields["credentials"].fields["token"] == nil {
		t.Errorf("secretTree() = %#v, want the token under credentials, one level down", tree)
	}
	if got := requiredJSONFieldNames(outer); !reflect.DeepEqual(got, []string{"name"}) {
		t.Errorf("requiredJSONFieldNames() = %#v, want [name]", got)
	}

	names := jsonFieldNames(outer)
	types := jsonFieldTypes(outer)
	for _, want := range []string{"credentials", "name"} {
		t.Run("accepts_"+want, func(t *testing.T) {
			if _, ok := names[want]; !ok {
				t.Errorf("jsonFieldNames() = %#v, want %q", names, want)
			}
			if _, ok := types[want]; !ok {
				t.Errorf("jsonFieldTypes() = %#v, want %q", types, want)
			}
		})
	}
	if _, ok := names["token"]; ok {
		t.Errorf("jsonFieldNames() = %#v, want no promoted token", names)
	}
	if _, ok := types["token"]; ok {
		t.Errorf("jsonFieldTypes() = %#v, want no promoted token", types)
	}
}

// TestInputSchemaForType_NoRequiredFields_PublishesNoRequiredKey verifies that
// a type whose fields are all optional publishes no "required" key at all. An
// empty or null "required" is not the same document: strict JSON Schema
// validators reject `"required": null`, and the MCP gateways that re-validate a
// served tool list are exactly the clients this key is written for.
func TestInputSchemaForType_NoRequiredFields_PublishesNoRequiredKey(t *testing.T) {
	type optionalOnlyInput struct {
		Name string `json:"name,omitempty"`
		Page int    `json:"page,omitempty"`
	}
	schema := inputSchemaForType(reflect.TypeFor[optionalOnlyInput]())
	if schema == nil {
		t.Fatal("inputSchemaForType() = nil, want a schema")
	}
	if value, has := schema["required"]; has {
		t.Errorf("schema[required] = %#v, want the key absent", value)
	}
}

// TestNormalizeParamAliases_AcceptedNameIsNeverRewritten verifies that a
// parameter the target type accepts is left where the caller put it. The id and
// iid rewrites exist for a caller that sent a generic name the action does not
// have; an action that has both `id` and `project_id` means two different
// things by them, and moving the value would run the call against the wrong
// object.
func TestNormalizeParamAliases_AcceptedNameIsNeverRewritten(t *testing.T) {
	t.Run("id", func(t *testing.T) {
		type idAndProjectIDInput struct {
			ID        string `json:"id"`
			ProjectID string `json:"project_id"`
		}
		got := normalizeParamAliases(map[string]any{"id": "7"}, reflect.TypeFor[idAndProjectIDInput]())
		if !reflect.DeepEqual(got, map[string]any{"id": "7"}) {
			t.Errorf("normalizeParamAliases() = %#v, want id untouched", got)
		}
	})
	t.Run("iid", func(t *testing.T) {
		type iidAndMergeRequestIIDInput struct {
			IID             int `json:"iid"`
			MergeRequestIID int `json:"merge_request_iid"`
		}
		got := normalizeParamAliases(map[string]any{"iid": 3}, reflect.TypeFor[iidAndMergeRequestIIDInput]())
		if !reflect.DeepEqual(got, map[string]any{"iid": 3}) {
			t.Errorf("normalizeParamAliases() = %#v, want iid untouched", got)
		}
	})
}

// TestNormalizeIIDAlias_NoIIDSuffixedField_LeavesTheParamAlone verifies a bare
// iid is only moved onto a field whose name ends in _iid. A merge_request_id is
// a different identifier than a merge_request_iid (GitLab numbers them
// separately, per project), so moving an iid onto it silently addresses another
// object; leaving the param in place produces the unknown-field error the model
// can act on instead.
func TestNormalizeIIDAlias_NoIIDSuffixedField_LeavesTheParamAlone(t *testing.T) {
	type mergeRequestIDOnlyInput struct {
		MergeRequestID int `json:"merge_request_id"`
	}
	got := normalizeParamAliases(map[string]any{"iid": 3}, reflect.TypeFor[mergeRequestIDOnlyInput]())
	if !reflect.DeepEqual(got, map[string]any{"iid": 3}) {
		t.Errorf("normalizeParamAliases() = %#v, want the iid left alone", got)
	}
}

// TestNormalizeEnvironmentIDAlias_NoEnvironmentIDParam_AddsNothing verifies the
// environment_id rewrite only fires when the caller actually sent that param.
// Writing the canonical name unconditionally would put a null `environment`
// into every call to an action that has one, which GitLab reads as a request to
// clear the field.
func TestNormalizeEnvironmentIDAlias_NoEnvironmentIDParam_AddsNothing(t *testing.T) {
	type environmentOnlyInput struct {
		Environment string `json:"environment"`
		Slug        string `json:"slug"`
	}
	got := normalizeParamAliases(map[string]any{"slug": "prod"}, reflect.TypeFor[environmentOnlyInput]())
	if !reflect.DeepEqual(got, map[string]any{"slug": "prod"}) {
		t.Errorf("normalizeParamAliases() = %#v, want no environment key", got)
	}
}

// TestExplainIDParamAlias_SchemaAcceptsID_ExplainsNothing verifies the
// explanation list stays empty when the schema declares `id` itself. The
// explanations are shown to the caller as what the server changed about their
// call, so reporting a rewrite that did not happen is a false statement about
// the request that was sent.
func TestExplainIDParamAlias_SchemaAcceptsID_ExplainsNothing(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"id":         map[string]any{"type": "string"},
			"project_id": map[string]any{"type": "string"},
		},
	}
	_, explanations := NormalizeParamAliasesForSchemaWithExplanation(map[string]any{"id": "7"}, schema)
	if len(explanations) != 0 {
		t.Errorf("explanations = %#v, want none", explanations)
	}
}

// TestNormalizeFilePathAlias_FieldSetGuards verifies the file_path split fires
// only for a target that has both halves of the split and not the whole path.
// The split writes two new params: sending `path` to an action that has no
// path, or splitting for an action that models file_path itself, turns a
// working call into an unknown-field rejection.
func TestNormalizeFilePathAlias_FieldSetGuards(t *testing.T) {
	const filePath = "packages/npm/package.tgz"

	t.Run("filename_without_path_is_left_alone", func(t *testing.T) {
		type filenameOnlyInput struct {
			Filename string `json:"filename"`
		}
		got := normalizeParamAliases(map[string]any{"file_path": filePath}, reflect.TypeFor[filenameOnlyInput]())
		if !reflect.DeepEqual(got, map[string]any{"file_path": filePath}) {
			t.Errorf("normalizeParamAliases() = %#v, want the file_path untouched", got)
		}
	})
	t.Run("path_without_filename_is_left_alone", func(t *testing.T) {
		type pathOnlyInput struct {
			Path string `json:"path"`
		}
		got := normalizeParamAliases(map[string]any{"file_path": filePath}, reflect.TypeFor[pathOnlyInput]())
		if !reflect.DeepEqual(got, map[string]any{"file_path": filePath}) {
			t.Errorf("normalizeParamAliases() = %#v, want the file_path untouched", got)
		}
	})
	t.Run("a_target_that_models_file_path_keeps_it", func(t *testing.T) {
		type allThreeInput struct {
			Path     string `json:"path"`
			Filename string `json:"filename"`
			FilePath string `json:"file_path"`
		}
		got := normalizeParamAliases(map[string]any{"file_path": filePath}, reflect.TypeFor[allThreeInput]())
		if !reflect.DeepEqual(got, map[string]any{"file_path": filePath}) {
			t.Errorf("normalizeParamAliases() = %#v, want the file_path untouched", got)
		}
	})
	t.Run("both_halves_and_no_file_path_splits", func(t *testing.T) {
		got := normalizeParamAliases(map[string]any{"file_path": filePath}, reflect.TypeFor[testPackageFilePathInput]())
		want := map[string]any{"path": "packages/npm", "filename": "package.tgz"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("normalizeParamAliases() = %#v, want %#v", got, want)
		}
	})
}

// TestNormalizeBranchAliases_Guards verifies the branch-alias copies fire only
// for a target that models both branches, and only for an alias carrying a
// branch name. A target with one branch field would otherwise be sent a
// target_branch it does not accept, and a blank ref would be copied over as a
// branch name, which GitLab answers with a 400 instead of the unknown-field
// diagnostic the model can correct.
func TestNormalizeBranchAliases_Guards(t *testing.T) {
	t.Run("one_branch_field_copies_nothing", func(t *testing.T) {
		type sourceBranchOnlyInput struct {
			SourceBranch string `json:"source_branch"`
		}
		params := map[string]any{"ref": "main", "to": "dev"}
		got := normalizeParamAliases(params, reflect.TypeFor[sourceBranchOnlyInput]())
		if !reflect.DeepEqual(got, params) {
			t.Errorf("normalizeParamAliases() = %#v, want %#v", got, params)
		}
	})
	t.Run("blank_ref_is_not_a_branch_name", func(t *testing.T) {
		params := map[string]any{"ref": "   "}
		got := normalizeParamAliases(params, reflect.TypeFor[testAliasInput]())
		if !reflect.DeepEqual(got, params) {
			t.Errorf("normalizeParamAliases() = %#v, want the blank ref left alone", got)
		}
	})
	t.Run("named_ref_becomes_the_source_branch", func(t *testing.T) {
		got := normalizeParamAliases(map[string]any{"ref": "main"}, reflect.TypeFor[testAliasInput]())
		if !reflect.DeepEqual(got, map[string]any{"source_branch": "main"}) {
			t.Errorf("normalizeParamAliases() = %#v, want source_branch=main", got)
		}
	})
}

// TestCoerceStructuredValue_RoleNameWithoutAccessLevelField_Unchanged verifies
// a role name in a list is only wrapped into an access_level object when the
// element type has that field. Wrapping it otherwise replaces the caller's
// value with an object the target cannot decode.
func TestCoerceStructuredValue_RoleNameWithoutAccessLevelField_Unchanged(t *testing.T) {
	type roleFreeRule struct {
		Name string `json:"name"`
	}
	value := []any{"developer"}
	coerced, changed := coerceStructuredValue("rules", value, reflect.TypeFor[[]roleFreeRule]())
	if changed || !reflect.DeepEqual(coerced, value) {
		t.Errorf("coerceStructuredValue() = (%#v, %v), want the list unchanged", coerced, changed)
	}
}

// TestNormalizeStructuredObjectFields_MaintainerDefaultGuards verifies the
// Maintainer default is added only to an object that models both an approval
// count and an access level, carries a count, and names no principal. Each of
// the three conditions is load-bearing: a default written onto an object that
// has no access_level field, or that already names who approves, or that asks
// for no approvals at all, invents an approval rule the caller never described.
func TestNormalizeStructuredObjectFields_MaintainerDefaultGuards(t *testing.T) {
	t.Run("no_access_level_field", func(t *testing.T) {
		type countOnlyRule struct {
			RequiredApprovals int `json:"required_approvals"`
		}
		got := normalizeStructuredObjectFields(map[string]any{"required_approvals": 2}, reflect.TypeFor[countOnlyRule]())
		if value, has := got["access_level"]; has {
			t.Errorf("access_level = %#v, want none: the rule type has no such field", value)
		}
	})
	t.Run("no_required_approvals_field", func(t *testing.T) {
		type accessLevelOnlyRule struct {
			AccessLevel int `json:"access_level"`
		}
		got := normalizeStructuredObjectFields(map[string]any{"approval_count": 2}, reflect.TypeFor[accessLevelOnlyRule]())
		if value, has := got["access_level"]; has {
			t.Errorf("access_level = %#v, want none: the rule type has no approval count", value)
		}
	})
	t.Run("no_approval_count_in_the_object", func(t *testing.T) {
		type approvalRule struct {
			RequiredApprovals int `json:"required_approvals"`
			AccessLevel       int `json:"access_level"`
		}
		got := normalizeStructuredObjectFields(map[string]any{}, reflect.TypeFor[approvalRule]())
		if value, has := got["access_level"]; has {
			t.Errorf("access_level = %#v, want none: the object asks for no approvals", value)
		}
	})
	t.Run("principal_already_named", func(t *testing.T) {
		type approvalRule struct {
			RequiredApprovals int `json:"required_approvals"`
			AccessLevel       int `json:"access_level"`
			UserID            int `json:"user_id"`
		}
		value := map[string]any{"required_approvals": 2, "user_id": 7}
		got := normalizeStructuredObjectFields(value, reflect.TypeFor[approvalRule]())
		if level, has := got["access_level"]; has {
			t.Errorf("access_level = %#v, want none: user 7 is who approves", level)
		}
	})
}

// TestIntegerFromString_Int64Bounds verifies the float fallback accepts a value
// an int64 can hold and refuses one it cannot. The bound is subtle enough to
// have been wrong: float64 cannot represent math.MaxInt64, and the conversion
// of that constant rounds *up* to 2^63, so a bound compared with > let 2^63
// itself through and int64(2^63) wrapped to math.MinInt64. A page size or an id
// of 2^63 therefore became a large negative number instead of an error.
func TestIntegerFromString_Int64Bounds(t *testing.T) {
	if float64(math.MaxInt64) != maxInt64AsFloatExclusive {
		t.Fatalf("float64(math.MaxInt64) = %v, want it to round up to 2^63 = %v", float64(math.MaxInt64), maxInt64AsFloatExclusive)
	}
	if minInt64AsFloat != -9223372036854775808.0 || int64(minInt64AsFloat) != math.MinInt64 {
		t.Fatalf("minInt64AsFloat = %v, want -2^63, which converts back to math.MinInt64 exactly", minInt64AsFloat)
	}

	cases := []struct {
		name    string
		text    string
		want    int64
		wantErr bool
	}{
		{name: "min_int64", text: "-9223372036854775808", want: math.MinInt64},
		{name: "min_int64_through_the_float_path", text: "-9223372036854775808.0", want: math.MinInt64},
		{name: "max_int64", text: "9223372036854775807", want: math.MaxInt64},
		{name: "one_above_max_int64", text: "9223372036854775808", wantErr: true},
		{name: "max_int64_through_the_float_path_rounds_up", text: "9223372036854775807.0", wantErr: true},
		{name: "exponent_notation", text: "1e3", want: 1000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := integerFromString(tc.text)
			if (err != nil) != tc.wantErr {
				t.Fatalf("integerFromString(%q) = %d, %v, want error %t", tc.text, got, err, tc.wantErr)
			}
			if !tc.wantErr && got != tc.want {
				t.Errorf("integerFromString(%q) = %d, want %d", tc.text, got, tc.want)
			}
		})
	}
}

// TestNumericIDString_Int64Bounds verifies a float-valued id is rendered only
// when an int64 can hold it. A JSON number always arrives as a float64, so this
// is the path an id takes on the wire, and a value at or above 2^63 used to be
// rendered as math.MinInt64 by an overflowing conversion.
func TestNumericIDString_Int64Bounds(t *testing.T) {
	cases := []struct {
		name  string
		value float64
		want  string
	}{
		{name: "small_id", value: 42, want: "42"},
		{name: "min_int64", value: -9223372036854775808, want: "-9223372036854775808"},
		{name: "two_pow_63", value: 9223372036854775808},
		{name: "well_above_int64", value: 1e19},
		{name: "fractional", value: 1.5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := numericIDString(tc.value)
			if ok != (tc.want != "") {
				t.Fatalf("numericIDString(%v) = %q, %v, want ok %t", tc.value, got, ok, tc.want != "")
			}
			if got != tc.want {
				t.Errorf("numericIDString(%v) = %q, want %q", tc.value, got, tc.want)
			}
		})
	}
}

// TestUnmarshalParams_UnsignedZero_IsAccepted verifies that "0" decodes into an
// unsigned field. Zero is the boundary the non-negative check is written
// around, and it is an ordinary value for an offset or a count, so refusing it
// would reject a call GitLab accepts.
func TestUnmarshalParams_UnsignedZero_IsAccepted(t *testing.T) {
	type unsignedCountInput struct {
		Count uint64 `json:"count"`
	}
	input, err := UnmarshalParams[unsignedCountInput](map[string]any{"count": "0"})
	if err != nil {
		t.Fatalf("UnmarshalParams(count=0) error = %v", err)
	}
	if input.Count != 0 {
		t.Errorf("Count = %d, want 0", input.Count)
	}
	if _, err = UnmarshalParams[unsignedCountInput](map[string]any{"count": "-1"}); err == nil {
		t.Error("UnmarshalParams(count=-1) error = nil, want a non-negative rejection")
	}
}

// TestUnmarshalParams_NumericStringsInsideASlice verifies the typed numeric
// coercion reaches slice elements. The fallback retry only rewrites top-level
// strings, so a list of numeric strings — what a model produces when it quotes
// every value — decodes only because the typed pass walks into the slice.
func TestUnmarshalParams_NumericStringsInsideASlice(t *testing.T) {
	type sliceOfIntsInput struct {
		IDs []int `json:"ids"`
	}
	input, err := UnmarshalParams[sliceOfIntsInput](map[string]any{"ids": []any{"1", "2"}})
	if err != nil {
		t.Fatalf("UnmarshalParams(ids) error = %v", err)
	}
	if !reflect.DeepEqual(input.IDs, []int{1, 2}) {
		t.Errorf("IDs = %#v, want [1 2]", input.IDs)
	}
}

// TestNormalizeParamAliasesForSchema_StringPropertyKeepsANonIDNumber verifies
// the numeric-id stringification is applied to identifier parameters only. A
// number sent for an ordinary string parameter stays a number and is reported
// by the validator as the type error it is, instead of being silently turned
// into a title or a description that reads "5".
func TestNormalizeParamAliasesForSchema_StringPropertyKeepsANonIDNumber(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"title":      map[string]any{"type": "string"},
			"project_id": map[string]any{"type": "string"},
		},
	}
	got := NormalizeParamAliasesForSchema(map[string]any{"title": 5, "project_id": 7}, schema)
	if got["title"] != 5 {
		t.Errorf("title = %#v, want the number 5 untouched", got["title"])
	}
	if got["project_id"] != "7" {
		t.Errorf("project_id = %#v, want the string \"7\"", got["project_id"])
	}
}

// TestNormalizeParamAliasesForSchema_LabelsArrayIsJoinedOnlyForAStringParam
// verifies the label list is comma-joined only where the schema declares the
// parameter as a string. GitLab's older endpoints take labels as CSV and the
// newer ones as an array; joining the list for an array parameter would send
// one label whose name contains commas, which GitLab creates rather than
// rejects.
func TestNormalizeParamAliasesForSchema_LabelsArrayIsJoinedOnlyForAStringParam(t *testing.T) {
	arraySchema := map[string]any{
		"properties": map[string]any{
			"labels": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
	}
	got := NormalizeParamAliasesForSchema(map[string]any{"labels": []any{"bug", "ux"}}, arraySchema)
	if !reflect.DeepEqual(got["labels"], []any{"bug", "ux"}) {
		t.Errorf("labels = %#v, want the array untouched", got["labels"])
	}

	stringSchema := map[string]any{"properties": map[string]any{"labels": map[string]any{"type": "string"}}}
	got = NormalizeParamAliasesForSchema(map[string]any{"labels": []any{"bug", "ux"}}, stringSchema)
	if got["labels"] != "bug,ux" {
		t.Errorf("labels = %#v, want the CSV bug,ux", got["labels"])
	}
}

// TestHasUnknownParamNames_SchemaWithoutProperties_ReportsNoUnknowns verifies a
// schema that lists no properties never calls a param unknown. It is the guard
// that lets the missing-required diagnostic be emitted: the two are exclusive,
// and a schema with an empty properties map would otherwise declare every param
// unknown and suppress the message that names what is missing.
func TestHasUnknownParamNames_SchemaWithoutProperties_ReportsNoUnknowns(t *testing.T) {
	params := map[string]any{"project_id": 1}
	if hasUnknownParamNames(map[string]any{"properties": map[string]any{}}, params) {
		t.Error("hasUnknownParamNames(empty properties) = true, want false")
	}
	if hasUnknownParamNames(map[string]any{}, params) {
		t.Error("hasUnknownParamNames(no properties key) = true, want false")
	}

	schema := map[string]any{"properties": map[string]any{"project_id": map[string]any{"type": "integer"}}}
	if hasUnknownParamNames(schema, params) {
		t.Error("hasUnknownParamNames(known param) = true, want false")
	}
	if !hasUnknownParamNames(schema, map[string]any{"porject_id": 1}) {
		t.Error("hasUnknownParamNames(misspelled param) = false, want true")
	}
}

// TestMetaCallName_NamesTheActionWhenThereIsOne verifies the log and telemetry
// name of a meta-tool call carries the action, and degrades to the bare tool
// name when the call named none. The refusal for a missing action is logged
// through this helper, so dropping the action would make every such record
// indistinguishable from the others.
func TestMetaCallName_NamesTheActionWhenThereIsOne(t *testing.T) {
	if got := metaCallName("gitlab_issue", "list"); got != "gitlab_issue/list" {
		t.Errorf("metaCallName(list) = %q, want gitlab_issue/list", got)
	}
	if got := metaCallName("gitlab_issue", ""); got != "gitlab_issue" {
		t.Errorf("metaCallName(no action) = %q, want gitlab_issue", got)
	}
}

// TestFinishToolResult_HintsInALaterContentBlock verifies the scan keeps
// looking past a text block that carries no hints. A formatter that writes a
// heading block and then the body puts the hints in the second block, and
// stopping at the first block would drop the next_steps a model reads before
// the payload.
func TestFinishToolResult_HintsInALaterContentBlock(t *testing.T) {
	type counted struct {
		HintableOutput
		Count int `json:"count"`
	}
	callResult := &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: "## Results\n"},
			&mcp.TextContent{Text: "| id |\n| -- |\n\n---\n💡 **Next steps:**\n- Get details\n"},
		},
	}
	_, structured := FinishToolResult(callResult, counted{Count: 1}, ActionRoute{}, nil)
	out, ok := structured.(counted)
	if !ok {
		t.Fatalf("FinishToolResult() = %T, want the typed output carrying next_steps", structured)
	}
	if !reflect.DeepEqual(out.NextSteps, []string{"Get details"}) {
		t.Errorf("next_steps = %#v, want [Get details]", out.NextSteps)
	}
	if out.Count != 1 {
		t.Errorf("count = %d, want 1", out.Count)
	}
}

// TestMetaToolDescriptionPrefix_GuidanceWithoutConfusions_OmitsAvoid verifies
// the "Avoid:" facet is written only when the domain listed confusions. The
// summary is served in every tools/list response, so an empty "Avoid:" costs
// tokens on thousands of lines and tells the model a list was provided when
// none was.
func TestMetaToolDescriptionPrefix_GuidanceWithoutConfusions_OmitsAvoid(t *testing.T) {
	routes := ActionMap{
		"list": Route(nil).WithParameterGuidance(map[string]ParameterGuidance{
			"project_id": {SemanticRole: "scope_project", ValueSource: "The project to list issues of."},
		}),
	}
	got := MetaToolDescriptionPrefix("gitlab_issue", routes)
	if !strings.Contains(got, "list.project_id: scope_project. Source: The project to list issues of.") {
		t.Errorf("prefix missing the guidance line: %q", got)
	}
	if strings.Contains(got, "Avoid:") {
		t.Errorf("prefix carries an empty Avoid facet: %q", got)
	}
}

// TestStripMetaToolDescriptionPrefix_HeaderEdgeCases verifies the stripper
// returns the description untouched for the shapes that are not a generated
// header, and walks off neither end of the line slice for a header with nothing
// after it. The function runs over every meta-tool description the docs and the
// llms files are generated from, so a panic here takes those generators down
// and a wrong strip silently deletes the first two lines of a hand-written
// description.
func TestStripMetaToolDescriptionPrefix_HeaderEdgeCases(t *testing.T) {
	cases := []struct {
		name        string
		description string
	}{
		{
			name:        "usage_example_without_the_schema_hint",
			description: "Use {\"action\":\"list\",\"params\":{...}}.\nSomething else entirely.\n\nManage GitLab issues.",
		},
		{
			name:        "header_with_no_body",
			description: "Use {\"action\":\"list\",\"params\":{...}}.\nAction params schema: gitlab://tools/gitlab_issue.<action>.",
		},
		{
			name:        "guidance_heading_with_no_bullets",
			description: "Use {\"action\":\"list\",\"params\":{...}}.\nAction params schema: gitlab://tools/gitlab_issue.<action>.\nAction guidance:",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := StripMetaToolDescriptionPrefix(tc.description); got != tc.description {
				t.Errorf("StripMetaToolDescriptionPrefix() = %q, want it unchanged", got)
			}
		})
	}
}

// TestBuildMetaToolSchema_FullKeepsWhatCompactStrips verifies full mode serves
// the reflected params schema as it is and compact mode is the one that drops
// the descriptions. Full mode exists to give the model the whole per-action
// schema in the tool list; compacting it there would make the two modes the
// same document at the full mode's cost for no gain.
func TestBuildMetaToolSchema_FullKeepsWhatCompactStrips(t *testing.T) {
	routes := ActionMap{"get": RouteAction[testRequiredInput, testOutput](nil, nil)}

	describedName := func(t *testing.T, mode string) map[string]any {
		t.Helper()
		params := metaDefinition(t, BuildMetaToolSchema(routes, mode), "get")
		fields, ok := resolveTopLevelRef(params)["properties"].(map[string]any)
		if !ok {
			t.Fatalf("%s params schema has no properties: %#v", mode, params)
		}
		name, ok := fields["name"].(map[string]any)
		if !ok {
			t.Fatalf("%s params schema has no name property: %#v", mode, fields)
		}
		return name
	}

	if got := describedName(t, MetaParamSchemaFull)["description"]; got != "Resource name" {
		t.Errorf("full mode name.description = %#v, want the reflected description", got)
	}
	if got, has := describedName(t, MetaParamSchemaCompact)["description"]; has {
		t.Errorf("compact mode name.description = %#v, want it stripped", got)
	}
}

// metaConfirmTestInput is the typed input of the routes the meta schema mode
// tests register, kept apart from the other test inputs so its reflected
// schema is not shared with them.
type metaConfirmTestInput struct {
	Name  string `json:"name" jsonschema:"Resource name,required"`
	Count int    `json:"count,omitempty" jsonschema:"How many"`
}

// callMetaToolInMode registers a meta tool with one destructive and one read
// route over metaConfirmTestInput under the given parameter schema mode,
// connects a client that cannot answer an elicitation, calls the tool with
// arguments, and returns the text a caller is told together with whether the
// call was refused and how many times each route ran.
func callMetaToolInMode(t *testing.T, mode string, arguments map[string]any) (text string, refused bool, deleted, read int) {
	t.Helper()
	routes := ActionMap{
		"delete": DestructiveAction(nil, func(_ context.Context, _ *gitlabclient.Client, _ metaConfirmTestInput) (testOutput, error) {
			deleted++
			return testOutput{Result: "deleted"}, nil
		}),
		"get": RouteAction(nil, func(_ context.Context, _ *gitlabclient.Client, _ metaConfirmTestInput) (testOutput, error) {
			read++
			return testOutput{Result: "read"}, nil
		}),
	}
	text, refused = callMetaToolRoutes(t, mode, routes, arguments)
	return text, refused, deleted, read
}

// callMetaToolRoutes registers a meta tool over routes under the given
// parameter schema mode, connects a client that cannot answer an elicitation,
// calls the tool with arguments, and returns the text a caller is told
// together with whether the call was refused.
func callMetaToolRoutes(t *testing.T, mode string, routes ActionMap, arguments map[string]any) (text string, refused bool) {
	t.Helper()
	restore := SetMetaParamSchemaModeScoped(mode)
	t.Cleanup(restore)

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	AddMetaTool(server, "meta_modes", "Test the schema modes.", routes, nil, nil)

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Wait() })
	client := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0.0.1"}, nil)
	clientSession, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })

	result, err := clientSession.CallTool(context.Background(), &mcp.CallToolParams{Name: "meta_modes", Arguments: arguments})
	if err != nil {
		return err.Error(), true
	}
	var parts []string
	for _, content := range result.Content {
		if tc, ok := content.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n"), result.IsError
}

// TestMetaTool_ParamsConfirm_ReachesTheHandlerInEveryMode verifies that a
// client which cannot answer an elicitation can confirm a destructive meta
// action through params.confirm under every parameter schema mode.
//
// The refusal of an unconfirmed destructive call tells the caller to re-send
// with confirm set, and the meta envelope keeps confirm inside params, so the
// served schema has to accept it there. Under full mode it did not: each
// branch inlined the route's reflected schema, which is closed and has no
// confirm property, so the call was refused by schema validation on every
// destructive action of every meta tool and no place for confirm passed.
func TestMetaTool_ParamsConfirm_ReachesTheHandlerInEveryMode(t *testing.T) {
	for _, mode := range []string{MetaParamSchemaOpaque, MetaParamSchemaCompact, MetaParamSchemaFull} {
		t.Run(mode, func(t *testing.T) {
			text, refused, deleted, _ := callMetaToolInMode(t, mode, map[string]any{
				"action": "delete",
				"params": map[string]any{"name": "x", "confirm": true},
			})
			if refused || deleted != 1 {
				t.Fatalf("call refused = %t, delete ran %d times, text %q; want the confirmed delete to run once", refused, deleted, text)
			}
		})
	}
}

// TestMetaTool_ValidationError_NamesTheField verifies that a call the served
// schema refuses under compact or full mode is told which field is wrong.
//
// With one oneOf branch per action, every mistake in any field was reported
// as "oneOf: did not validate against any of [<anonymous schema> ...]", which
// names neither the action nor the field, so a model had nothing to correct
// the call by. The dispatcher holds each action's params to its own
// definition under $defs and reports its error as it is, which names a field
// that is missing or of the wrong type.
func TestMetaTool_ValidationError_NamesTheField(t *testing.T) {
	tests := []struct {
		name   string
		mode   string
		params map[string]any
	}{
		{name: "full refuses a missing required field", mode: MetaParamSchemaFull, params: map[string]any{}},
		{name: "full refuses a string for an integer", mode: MetaParamSchemaFull, params: map[string]any{"name": "x", "count": "five"}},
		{name: "compact refuses a string for an integer", mode: MetaParamSchemaCompact, params: map[string]any{"name": "x", "count": "five"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, refused, _, read := callMetaToolInMode(t, tt.mode, map[string]any{"action": "get", "params": tt.params})
			if !refused || read != 0 {
				t.Fatalf("call refused = %t, get ran %d times, text %q; want the schema to refuse it", refused, read, text)
			}
			field := "count"
			if len(tt.params) == 0 {
				field = "name"
			}
			if !strings.Contains(text, field) {
				t.Errorf("refusal %q does not name the field %q", text, field)
			}
			if strings.Contains(text, "oneOf") {
				t.Errorf("refusal %q is the oneOf summary that names no field", text)
			}
		})
	}
}

// TestMetaTool_InlineModes_HoldParamsToTheActionsDefinition verifies what the
// compact and full modes refuse before an action runs: the call is held to the
// params schema the envelope serves for its action under $defs, and a call
// that leaves params out is held to it as an empty object.
//
// The root allOf of if/then conditionals that used to do this asked for
// params as well, so an action that takes no argument was refused when the
// call left it out, in these two modes alone. The check it was there for, that
// an action's required fields are asked for when params is missing, is kept:
// full still refuses such a call and names the field.
func TestMetaTool_InlineModes_HoldParamsToTheActionsDefinition(t *testing.T) {
	cases := []struct {
		name      string
		mode      string
		arguments map[string]any
		refused   bool
		mentions  string
	}{
		{name: "full names the field a left-out params lacks", mode: MetaParamSchemaFull, arguments: map[string]any{"action": "get"}, refused: true, mentions: "name"},
		{name: "full runs an action needing nothing without params", mode: MetaParamSchemaFull, arguments: map[string]any{"action": "list"}},
		{name: "compact runs an action needing nothing without params", mode: MetaParamSchemaCompact, arguments: map[string]any{"action": "list"}},
		{name: "full refuses a parameter the action does not take", mode: MetaParamSchemaFull, arguments: map[string]any{"action": "get", "params": map[string]any{"name": "x", "flavor": "mint"}}, refused: true, mentions: "flavor"},
		{name: "compact refuses a value of the wrong type", mode: MetaParamSchemaCompact, arguments: map[string]any{"action": "list", "params": map[string]any{"name": 5}}, refused: true, mentions: "name"},
		{name: "opaque leaves the type to the handler", mode: MetaParamSchemaOpaque, arguments: map[string]any{"action": "get", "params": map[string]any{"name": "x", "count": 2}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ran := 0
			routes := ActionMap{
				"get": RouteAction(nil, func(_ context.Context, _ *gitlabclient.Client, _ metaConfirmTestInput) (testOutput, error) {
					ran++
					return testOutput{Result: "read"}, nil
				}),
				"list": RouteAction(nil, func(_ context.Context, _ *gitlabclient.Client, _ optionalIndividualInput) (testOutput, error) {
					ran++
					return testOutput{Result: "listed"}, nil
				}),
			}
			text, refused := callMetaToolRoutes(t, tc.mode, routes, tc.arguments)
			if refused != tc.refused {
				t.Fatalf("call refused = %t, text %q, want refused %t", refused, text, tc.refused)
			}
			if wantRuns := map[bool]int{true: 0, false: 1}[tc.refused]; ran != wantRuns {
				t.Errorf("the action ran %d times, want %d", ran, wantRuns)
			}
			if !strings.Contains(text, tc.mentions) {
				t.Errorf("answer %q does not name %q", text, tc.mentions)
			}
		})
	}
}

// TestMetaParamsGuard_HoldsNothingItCannotRead verifies the three ways the
// params check of the inline modes stands aside: under a mode that serves no
// definitions there is no check at all, a call naming an action the envelope
// defines nothing for passes to the dispatcher, which answers it, and so does
// one whose definition cannot be resolved, which the SDK would have refused
// to register. The refusal of a call the definition rejects is worded with the
// tool, the action and the validator's finding.
func TestMetaParamsGuard_HoldsNothingItCannotRead(t *testing.T) {
	envelope := map[string]any{"$defs": map[string]any{
		"get":    map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}}},
		"broken": map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string", "pattern": "("}}},
	}}
	if metaParamsGuard("gitlab_widget", envelope, MetaParamSchemaOpaque) != nil {
		t.Error("opaque mode has a params check, want none")
	}
	guard := metaParamsGuard("gitlab_widget", envelope, MetaParamSchemaFull)
	if guard == nil {
		t.Fatal("full mode has no params check")
	}
	cases := []struct {
		name  string
		input MetaToolInput
		want  string
	}{
		{name: "an action with no definition", input: MetaToolInput{Action: "list", Params: map[string]any{"name": 5}}},
		{name: "a definition that cannot be resolved", input: MetaToolInput{Action: "broken", Params: map[string]any{"name": 5}}},
		{name: "params the definition takes", input: MetaToolInput{Action: "get", Params: map[string]any{"name": "x"}}},
		{name: "params it does not", input: MetaToolInput{Action: "get", Params: map[string]any{"name": 5}}, want: "gitlab_widget/get: params do not match the schema of this action: "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			refusal := guard(tc.input)
			if tc.want == "" {
				if refusal != nil {
					t.Fatalf("guard() = %#v, want the call passed on", refusal)
				}
				return
			}
			if refusal == nil || !refusal.IsError {
				t.Fatalf("guard() = %#v, want an error result", refusal)
			}
			if text := refusal.Content[0].(*mcp.TextContent).Text; !strings.HasPrefix(text, tc.want) || !strings.Contains(text, "name") {
				t.Errorf("refusal %q, want it to open with %q and name the field", text, tc.want)
			}
		})
	}
}

// TestMetaParamsGuard_RootCombinators_AreLeftToTheHandler verifies that the
// params check of the inline modes holds a call to its action's definition
// without the combinators and conditionals at the definition's root, and to
// everything else in it, and that it leaves the served definition as it was.
//
// A root oneOf or anyOf is how an action states alternatives, which its
// handler refuses in words that name the parameters. The check used to hold a
// call to them as well, and refused one completing no alternative with the
// validator's "oneOf: did not validate against any of [<anonymous schema>
// ...]", before the handler and in place of its words (issue 1884).
func TestMetaParamsGuard_RootCombinators_AreLeftToTheHandler(t *testing.T) {
	branch := map[string]any{"required": []any{"cn"}}
	definition := map[string]any{
		"type":       "object",
		"properties": map[string]any{"name": map[string]any{"type": "string"}, "cn": map[string]any{"type": "string"}},
		"required":   []any{"name"},
		"allOf":      []any{branch}, "anyOf": []any{branch}, "oneOf": []any{branch},
		"not": map[string]any{"required": []any{"name"}}, "if": branch, "then": branch, "else": branch,
	}
	guard := metaParamsGuard("gitlab_widget", map[string]any{"$defs": map[string]any{"add": definition}}, MetaParamSchemaFull)
	if guard == nil {
		t.Fatal("full mode has no params check")
	}
	cases := []struct {
		name    string
		params  map[string]any
		refused string
	}{
		{name: "a call completing no root alternative", params: map[string]any{"name": "x"}},
		{name: "a call leaving out a required field", params: map[string]any{"cn": "dev"}, refused: "name"},
		{name: "a call with a value of the wrong type", params: map[string]any{"name": 5}, refused: "name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			refusal := guard(MetaToolInput{Action: "add", Params: tc.params})
			if tc.refused == "" {
				if refusal != nil {
					t.Fatalf("guard() = %#v, want the call passed on to the handler", refusal)
				}
				return
			}
			if refusal == nil || !refusal.IsError {
				t.Fatalf("guard() = %#v, want an error result", refusal)
			}
			if text := refusal.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, tc.refused) {
				t.Errorf("refusal %q does not name %q", text, tc.refused)
			}
		})
	}
	for _, keyword := range rootCombinatorKeywords {
		if _, kept := definition[keyword]; !kept {
			t.Errorf("the served definition lost %s, which the check must leave as it is", keyword)
		}
	}
}

// ldapLinkTestInput is the input of a test route whose schema states at its
// root that a call names exactly one of cn and filter, as the LDAP group
// link's does.
type ldapLinkTestInput struct {
	GroupID string `json:"group_id" jsonschema:"Group,required"`
	CN      string `json:"cn,omitempty" jsonschema:"Common name"`
	Filter  string `json:"filter,omitempty" jsonschema:"LDAP filter"`
}

// TestMetaTool_RootAlternativeMiss_IsRefusedByTheHandlerInEveryMode verifies
// that a meta call completing none, or two, of the alternatives its action
// states at the root of its schema reaches the action's handler under every
// parameter schema mode, and is refused there in the handler's words, which
// name the parameters.
//
// Under full the params check used to refuse it first, with the validator's
// summary of a failed oneOf, which names no parameter (issue 1884). A value of
// the wrong type is still refused by the check before the handler runs.
func TestMetaTool_RootAlternativeMiss_IsRefusedByTheHandlerInEveryMode(t *testing.T) {
	const handlerRefusal = "ldap_link_add: exactly one of cn or filter is required"
	cases := []struct {
		name     string
		params   map[string]any
		reaches  bool
		mentions string
	}{
		{name: "naming neither", params: map[string]any{"group_id": "g"}, reaches: true, mentions: handlerRefusal},
		{name: "naming both", params: map[string]any{"group_id": "g", "cn": "dev", "filter": "(cn=dev)"}, reaches: true, mentions: handlerRefusal},
		{name: "a value of the wrong type", params: map[string]any{"group_id": "g", "cn": 5}, mentions: "cn"},
	}
	for _, mode := range []string{MetaParamSchemaOpaque, MetaParamSchemaCompact, MetaParamSchemaFull} {
		for _, tc := range cases {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				ran := 0
				route := RouteAction(nil, func(_ context.Context, _ *gitlabclient.Client, input ldapLinkTestInput) (testOutput, error) {
					ran++
					if (input.CN == "") == (input.Filter == "") {
						return testOutput{}, errors.New(handlerRefusal)
					}
					return testOutput{Result: "added"}, nil
				})
				spec := NewActionSpec("ldap_link_add", route, ActionSpecOptions{
					InputSchemaOverrides: []InputSchemaOverride{SchemaOneOfRequired("cn", "filter")},
				})
				text, refused := callMetaToolRoutes(t, mode, ActionMap{"ldap_link_add": spec.Route}, map[string]any{
					"action": "ldap_link_add",
					"params": tc.params,
				})
				if !refused {
					t.Fatalf("call answered %q, want a refusal", text)
				}
				if wantRuns := map[bool]int{true: 1, false: 0}[tc.reaches]; ran != wantRuns {
					t.Errorf("the handler ran %d times, want %d (text %q)", ran, wantRuns, text)
				}
				if !strings.Contains(text, tc.mentions) {
					t.Errorf("refusal %q does not name %q", text, tc.mentions)
				}
				if tc.reaches && strings.Contains(text, "oneOf") {
					t.Errorf("refusal %q is the oneOf summary that names no parameter", text)
				}
			})
		}
	}
}

// TestResolveMetaDefinition_RefusesWhatIsNoSchema verifies a definition is
// resolved only when it is one: a value JSON cannot hold, a keyword of the
// wrong type and a pattern that does not compile each resolve to nothing.
func TestResolveMetaDefinition_RefusesWhatIsNoSchema(t *testing.T) {
	cases := map[string]map[string]any{
		"a value JSON cannot hold": {"type": "object", "x_hook": func() {}},
		"a type that is a number":  {"type": 5},
		"a pattern that is broken": {"type": "string", "pattern": "("},
	}
	for name, definition := range cases {
		t.Run(name, func(t *testing.T) {
			if resolved := resolveMetaDefinition(definition); resolved != nil {
				t.Errorf("resolveMetaDefinition(%#v) = %v, want nil", definition, resolved)
			}
		})
	}
	if resolveMetaDefinition(map[string]any{"type": "object"}) == nil {
		t.Error("resolveMetaDefinition() of an object schema = nil, want it resolved")
	}
}
