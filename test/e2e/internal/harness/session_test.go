// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// session_test.go covers what a server shape is and what starting one proves.
//
// The configuration half is offline: a shape is a key, a label and a set of
// environment variables, and each of those is what decides whether two tests
// share a process. The last test is the whole thing: the real binary, started
// on each of the three surfaces against a stub GitLab, serving exactly what
// the shared assemblers say it should and answering a call made by canonical
// action ID.

package harness

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/e2ecalls"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/e2erelease"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actiongrants"
)

// stubToken is the credential the harness's own tests run with. It reaches
// only the stub GitLab, which authenticates nobody.
const stubToken = "glpat-harness-stub"

// stubInstance builds the instance a harness test drives: a stub GitLab, a
// client for it, and the facts a probe of it reports.
//
// It exists because the package-wide bootstrap needs a real GitLab and these
// tests must not. Everything below the bootstrap is the same code a real run
// uses, including the probe.
func stubInstance(t *testing.T) *instance {
	t.Helper()
	return instanceForStub(t, startStubGitLab(t))
}

// instanceForStub builds the instance a harness test drives against a stub
// GitLab the caller chose.
//
// Split from stubInstance because the tier is a property of the instance the
// probe finds: a test of the licensed catalog needs a stub that answers the
// license endpoint, and a test of everything else needs one that does not.
func instanceForStub(t *testing.T, stub *httptest.Server) *instance {
	t.Helper()

	client, err := gitlabclient.NewClientWithToken(stub.URL, stubToken, false)
	if err != nil {
		t.Fatalf("building a client for the stub: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	facts, err := probe(ctx, client, stub.URL, false, stubToken)
	if err != nil {
		t.Fatalf("probing the stub: %v", err)
	}

	return &instance{
		settings:    testSettings(map[string]string{envGitLabURL: stub.URL, envGitLabToken: stubToken}),
		requirement: Any,
		pkg:         "harness",
		runID:       configuredRunID(time.Now(), "", "harness"),
		facts:       facts,
		client:      client,
	}
}

// TestSessionCredential_ATierLeftUnanswered_IsRefused checks that a session's
// own credential whose tier GitLab leaves unanswered is refused with the step
// named, rather than recorded as the Free the probe falls back to, which would
// build every expectation of the session on the wrong catalog.
func TestSessionCredential_ATierLeftUnanswered_IsRefused(t *testing.T) {
	const unanswered = "glpat-harness-unanswered"
	stub := startStubGitLab(t, stubRoute{pattern: "/api/v4/license", handler: func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") == unanswered {
			<-r.Context().Done()
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}})
	inst := instanceForStub(t, stub)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()

	_, err := sessionCredential(ctx, inst, unanswered)

	if err == nil || !strings.Contains(err.Error(), "the session's own credential") || !strings.Contains(err.Error(), "left license") ||
		!errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("sessionCredential() error = %v, want the unanswered license named and the deadline wrapped", err)
	}
}

// TestSessionConn_ClientOptions_DeliverWhatANotificationNames checks the two
// notification handlers a session's client is built with: a resource-updated
// notification wakes the watchers of the URI it names and a progress
// notification is filed under its token, while one that arrives with no params,
// or as no request at all, is dropped rather than read. The SDK calls both on
// its own goroutine, where reading the params of either would take the whole
// run down instead of failing one test.
func TestSessionConn_ClientOptions_DeliverWhatANotificationNames(t *testing.T) {
	const uri = "gitlab://project/1"
	const token = "harness-progress"
	conn := &sessionConn{cfg: ServerConfig{}.normalized(), notifier: newUpdateNotifier(), progress: newProgressCollector()}
	options := conn.clientOptions()
	updates := conn.notifier.watch(uri)
	conn.progress.expect(token)

	options.ResourceUpdatedHandler(t.Context(), nil)
	options.ResourceUpdatedHandler(t.Context(), &mcp.ResourceUpdatedNotificationRequest{})
	options.ProgressNotificationHandler(t.Context(), nil)
	options.ProgressNotificationHandler(t.Context(), &mcp.ProgressNotificationClientRequest{})

	if len(updates) != 0 {
		t.Errorf("watchers woken = %d by notifications without params, want 0", len(updates))
	}

	options.ResourceUpdatedHandler(t.Context(), &mcp.ResourceUpdatedNotificationRequest{
		Params: &mcp.ResourceUpdatedNotificationParams{URI: uri},
	})
	options.ProgressNotificationHandler(t.Context(), &mcp.ProgressNotificationClientRequest{
		Params: &mcp.ProgressNotificationParams{ProgressToken: token, Progress: 1, Total: 2},
	})

	if len(updates) != 1 {
		t.Errorf("watchers woken = %d by a notification naming %s, want 1", len(updates), uri)
	}
	notes := conn.progress.collect(token)
	if len(notes) != 1 || notes[0].Progress != 1 || notes[0].Total != 2 {
		t.Errorf("progress collected = %+v, want the one note the full notification carried", notes)
	}
}

// TestServerConfig_EmptyFields_TakeTheBinarysOwnDefaults checks that a
// configuration nobody filled in describes the server a client gets with
// nothing set.
//
// It matters because the default surface is the one a deployment serves and
// the one the suite should exercise most: a harness whose empty configuration
// meant meta would have every unqualified test running on a surface almost
// nobody uses.
func TestServerConfig_EmptyFields_TakeTheBinarysOwnDefaults(t *testing.T) {
	normalized := ServerConfig{}.normalized()

	cases := []struct {
		name string
		got  string
		want string
	}{
		{name: "surface", got: normalized.Surface.String(), want: SurfaceDynamic.String()},
		{name: "mode", got: normalized.Mode.String(), want: ModeDefault.String()},
		{name: "capabilities", got: normalized.Capabilities.String(), want: CapabilitiesFull.String()},
		{name: "elicitation", got: normalized.Elicitation.String(), want: ElicitationNone.String()},
		{name: "transport", got: normalized.Transport.String(), want: TransportStdio.String()},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if testCase.got != testCase.want {
				t.Errorf("%s = %q, want %q", testCase.name, testCase.got, testCase.want)
			}
		})
	}
}

// TestServerConfig_Invalid_IsRefusedWithAReason checks that a configuration
// the harness cannot start says so rather than starting something else.
func TestServerConfig_Invalid_IsRefusedWithAReason(t *testing.T) {
	cases := []struct {
		name   string
		config ServerConfig
		want   string
	}{
		{name: "unknown surface", config: ServerConfig{Surface: Surface("everything")}, want: "unknown tool surface"},
		{name: "unknown mode", config: ServerConfig{Mode: Mode("paranoid")}, want: "unknown protective mode"},
		{name: "unknown capability surface", config: ServerConfig{Capabilities: CapabilitySurface("some")}, want: "unknown capability surface"},
		{name: "scripted with no responder", config: ServerConfig{Elicitation: ElicitationScripted}, want: "needs a Responder"},
		{name: "unknown transport", config: ServerConfig{Transport: TransportKind("carrier pigeon")}, want: "unknown transport"},
		{name: "unknown tier pin", config: ServerConfig{Tier: TierPin("enterprise")}, want: "unknown tier pin"},
		{name: "unknown schema mode", config: ServerConfig{MetaParamSchema: MetaParamSchema("verbose")}, want: "unknown meta parameter-schema mode"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := testCase.config.normalized().validate()
			if err == nil {
				t.Fatalf("%#v was accepted", testCase.config)
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Errorf("the refusal is %q, want it to mention %q", err, testCase.want)
			}
		})
	}
}

// TestServerConfig_Key_SeparatesWhatMakesADifferentServer pins which
// differences get a process of their own.
//
// The credential is in the key because the scopes it carries narrow the
// catalog before anything is registered, and the instance because the same
// shape against another GitLab is another server. A key that ignored either
// would hand a test a session serving a catalog built for somebody else.
func TestServerConfig_Key_SeparatesWhatMakesADifferentServer(t *testing.T) {
	base := ServerConfig{}.normalized()
	baseKey := base.key("https://gitlab.test", "token-a")

	cases := []struct {
		name   string
		config ServerConfig
		url    string
		token  string
	}{
		{name: "surface", config: ServerConfig{Surface: SurfaceMeta}, url: "https://gitlab.test", token: "token-a"},
		{name: "mode", config: ServerConfig{Mode: ModeReadOnly}, url: "https://gitlab.test", token: "token-a"},
		{name: "capabilities", config: ServerConfig{Capabilities: CapabilitiesMinimal}, url: "https://gitlab.test", token: "token-a"},
		{name: "exclusions", config: ServerConfig{ExcludeTools: []string{"gitlab_issue"}}, url: "https://gitlab.test", token: "token-a"},
		{name: "elicitation", config: ServerConfig{Elicitation: ElicitationAutoAccept}, url: "https://gitlab.test", token: "token-a"},
		{name: "tier pin", config: ServerConfig{Tier: TierUltimate}, url: "https://gitlab.test", token: "token-a"},
		// It changes no tool name, so nothing the served-set check compares
		// would notice two sessions sharing one process; what the second would
		// be served is the first's schemas, which is the whole of what this
		// mode decides.
		{name: "schema mode", config: ServerConfig{MetaParamSchema: MetaParamSchemaCompact}, url: "https://gitlab.test", token: "token-a"},
		{name: "instance", config: ServerConfig{}, url: "https://other.test", token: "token-a"},
		{name: "credential", config: ServerConfig{}, url: "https://gitlab.test", token: "token-b"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			key := testCase.config.normalized().key(testCase.url, testCase.token)
			if key == baseKey {
				t.Errorf("%s does not change the session key: both are %q", testCase.name, key)
			}
		})
	}

	if again := base.key("https://gitlab.test", "token-a"); again != baseKey {
		t.Errorf("the same configuration produced two keys: %q and %q", baseKey, again)
	}
}

// TestServerConfig_Key_CarriesNoCredential checks that the key a failure
// message and a log line carry does not carry the token.
func TestServerConfig_Key_CarriesNoCredential(t *testing.T) {
	key := ServerConfig{}.normalized().key("https://gitlab.test", "glpat-secret-value")

	if strings.Contains(key, "glpat-secret-value") {
		t.Errorf("the session key carries the credential: %q", key)
	}
}

// TestServerConfig_Private_GetsAServerOfItsOwn checks that two private
// sessions of one shape never share a process.
func TestServerConfig_Private_GetsAServerOfItsOwn(t *testing.T) {
	private := ServerConfig{Private: true}.normalized()

	first := private.key("https://gitlab.test", "token")
	second := private.key("https://gitlab.test", "token")

	if first == second {
		t.Fatalf("two private sessions share the key %q", first)
	}
}

// TestServerConfig_PrivateSessions_AreTheAskedAndTheScripted pins the one
// predicate both halves of a private session read: the key nothing else can
// name, and the close when the test that opened it ends.
func TestServerConfig_PrivateSessions_AreTheAskedAndTheScripted(t *testing.T) {
	cases := []struct {
		name   string
		config ServerConfig
		want   bool
	}{
		{name: "asked for", config: ServerConfig{Private: true}, want: true},
		{name: "scripted", config: ServerConfig{Elicitation: ElicitationScripted}, want: true},
		{name: "auto-accepting", config: ServerConfig{Elicitation: ElicitationAutoAccept}, want: false},
		{name: "ordinary", config: ServerConfig{}, want: false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := testCase.config.normalized().private(); got != testCase.want {
				t.Errorf("private() = %t, want %t", got, testCase.want)
			}
		})
	}
}

// TestSession_ScriptedElicitation_ItsChildEndsWithItsTest is the lifetime half
// of a scripted session being private.
//
// A scripted session always had a key of its own, so no later test could reach
// its child, and it was closed only when a test had also set Private: every
// other one ran until the package ended. The scenario that drives the four
// guided flows on three surfaces opens twelve of them, four on the individual
// surface, so the leak was a dozen servers per run for nothing.
func TestSession_ScriptedElicitation_ItsChildEndsWithItsTest(t *testing.T) {
	inst := stubInstance(t)

	var proc *serverProcess
	t.Run("scripted", func(t *testing.T) {
		env := newEnv(t, inst)
		session := env.Session(ServerConfig{
			Elicitation:  ElicitationScripted,
			Responder:    acceptElicitation,
			Capabilities: CapabilitiesMinimal,
		})
		proc = session.conn.proc
		if !proc.alive() {
			t.Fatal("the scripted session's child is not running while its test is")
		}
	})

	if proc == nil {
		t.Fatal("the subtest opened no session")
	}
	if !proc.waitForExit(time.Now().Add(10 * time.Second)) {
		t.Errorf("the scripted session's child %s is still running after the test that opened it ended", proc.label)
	}
}

// TestServerConfig_ChildVariables_AreTheOnesTheBinaryReads pins the mapping
// from a shape to the environment the server is started with.
//
// Every entry here is a variable cmd/server itself consults. That is the whole
// contract of this type: a field with no variable behind it would describe a
// server the harness could produce and a deployment could not.
func TestServerConfig_ChildVariables_AreTheOnesTheBinaryReads(t *testing.T) {
	cases := []struct {
		name   string
		config ServerConfig
		want   map[string]string
	}{
		{
			name:   "default",
			config: ServerConfig{},
			want: map[string]string{
				"GITLAB_MCP_TOOL_SURFACE":       "dynamic",
				"GITLAB_MCP_CAPABILITY_SURFACE": "full",
				"GITLAB_MCP_READ_ONLY":          "false",
				"GITLAB_MCP_SAFE_MODE":          "false",
			},
		},
		{
			name:   "read-only meta",
			config: ServerConfig{Surface: SurfaceMeta, Mode: ModeReadOnly},
			want: map[string]string{
				"GITLAB_MCP_TOOL_SURFACE": "meta",
				"GITLAB_MCP_READ_ONLY":    "true",
				"GITLAB_MCP_SAFE_MODE":    "false",
			},
		},
		{
			name:   "safe individual with exclusions",
			config: ServerConfig{Surface: SurfaceIndividual, Mode: ModeSafe, ExcludeTools: []string{"gitlab_project_delete", "gitlab_issue"}},
			want: map[string]string{
				"GITLAB_MCP_TOOL_SURFACE":  "individual",
				"GITLAB_MCP_READ_ONLY":     "false",
				"GITLAB_MCP_SAFE_MODE":     "true",
				"GITLAB_MCP_EXCLUDE_TOOLS": "gitlab_issue,gitlab_project_delete",
			},
		},
		{
			// The absence of the variable is what asks the child to detect the
			// tier, so an empty value here is the assertion and not a gap: a
			// GITLAB_MCP_TIER of "" would be a configuration error.
			name:   "no tier pinned",
			config: ServerConfig{},
			want:   map[string]string{"GITLAB_MCP_TIER": ""},
		},
		{
			name:   "pinned tier",
			config: ServerConfig{Tier: TierUltimate},
			want:   map[string]string{"GITLAB_MCP_TIER": "ultimate"},
		},
		{
			// The same rule as the tier, for the same reason: the variable's
			// absence is what asks the child to apply its own default, and
			// writing the default here would freeze this harness's idea of
			// what that default is on the day it was written.
			name:   "the default schema mode",
			config: ServerConfig{},
			want:   map[string]string{"GITLAB_MCP_META_PARAM_SCHEMA": ""},
		},
		{
			name:   "the default schema mode asked for by name",
			config: ServerConfig{MetaParamSchema: MetaParamSchemaOpaque},
			want:   map[string]string{"GITLAB_MCP_META_PARAM_SCHEMA": ""},
		},
		{
			name:   "a schema mode that is not the default",
			config: ServerConfig{MetaParamSchema: MetaParamSchemaFull},
			want:   map[string]string{"GITLAB_MCP_META_PARAM_SCHEMA": "full"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			vars := testCase.config.normalized().childVariables()
			for key, want := range testCase.want {
				if vars[key] != want {
					t.Errorf("%s = %q, want %q", key, vars[key], want)
				}
			}
		})
	}
}

// TestServerConfig_ChildVariables_WhatIsNotAskedForIsNotSet holds the three
// variables a child must not see at all when the configuration asks for
// nothing, which the table above cannot tell apart from a variable set to the
// empty string: an empty exclusion list, tier or schema mode is a different
// instruction from none.
func TestServerConfig_ChildVariables_WhatIsNotAskedForIsNotSet(t *testing.T) {
	vars := ServerConfig{}.normalized().childVariables()

	for _, key := range []string{"GITLAB_MCP_EXCLUDE_TOOLS", "GITLAB_MCP_TIER", "GITLAB_MCP_META_PARAM_SCHEMA"} {
		t.Run(key, func(t *testing.T) {
			if value, present := vars[key]; present {
				t.Errorf("%s is set to %q for a configuration that asked for nothing", key, value)
			}
		})
	}
}

// TestServerConfig_Label_NamesTheShapeWithoutHashes checks that the name a
// record and a server log carry reads as the configuration it describes.
func TestServerConfig_Label_NamesTheShapeWithoutHashes(t *testing.T) {
	cases := []struct {
		name    string
		config  ServerConfig
		private int64
		want    string
	}{
		{name: "default", config: ServerConfig{}, want: "dynamic-default-full"},
		{name: "read-only meta", config: ServerConfig{Surface: SurfaceMeta, Mode: ModeReadOnly}, want: "meta-read-only-full"},
		{name: "excluded", config: ServerConfig{ExcludeTools: []string{"gitlab_issue"}}, want: "dynamic-default-full-excluded"},
		{name: "auto-accepting", config: ServerConfig{Elicitation: ElicitationAutoAccept}, want: "dynamic-default-full-auto-accept"},
		{name: "private", config: ServerConfig{Private: true}, private: 3, want: "dynamic-default-full-private3"},
		{name: "pinned tier", config: ServerConfig{Tier: TierPremium}, want: "dynamic-default-full-premium"},
		{name: "the default schema mode", config: ServerConfig{MetaParamSchema: MetaParamSchemaOpaque}, want: "dynamic-default-full"},
		{name: "compact schemas", config: ServerConfig{Surface: SurfaceMeta, MetaParamSchema: MetaParamSchemaCompact}, want: "meta-default-full-compact"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if label := testCase.config.normalized().label(testCase.private); label != testCase.want {
				t.Errorf("label = %q, want %q", label, testCase.want)
			}
		})
	}
}

// TestServerConfig_ResolvedTier_PrefersThePinOverDetection pins the one answer
// both the child's catalog and the harness's expectation of it are built from.
//
// The two have to agree or nothing else works: the child registers the tier it
// was given and the harness compares what it served against a catalog it
// assembles here, so a resolution that differed would fail every session that
// pinned a tier with a served-set mismatch rather than a message about tiers.
func TestServerConfig_ResolvedTier_PrefersThePinOverDetection(t *testing.T) {
	cases := []struct {
		name     string
		pin      TierPin
		detected edition.Tier
		build    edition.Build
		want     edition.Tier
	}{
		{name: "no pin keeps detection", pin: TierDetect, detected: edition.Ultimate, want: edition.Ultimate},
		{name: "no pin keeps a detected free", pin: TierDetect, detected: edition.Free, want: edition.Free},
		{name: "free pins below detection", pin: TierFree, detected: edition.Ultimate, want: edition.Free},
		{name: "premium pins above detection", pin: TierPremium, detected: edition.Free, want: edition.Premium},
		{name: "ultimate pins above detection", pin: TierUltimate, detected: edition.Free, want: edition.Ultimate},
		{name: "ultimate pins on an Enterprise Edition build", pin: TierUltimate, build: edition.BuildEnterprise, want: edition.Ultimate},
		{name: "a paid pin is Free on Community Edition", pin: TierUltimate, build: edition.BuildCommunity, want: edition.Free},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := ServerConfig{Tier: testCase.pin}.normalized()
			if tier := cfg.resolvedTier(credentialFacts{tier: testCase.detected, build: testCase.build}); tier != testCase.want {
				t.Errorf("resolvedTier(%s) = %s, want %s", testCase.detected, tier, testCase.want)
			}
		})
	}
}

// TestAllTierPins_AreEveryPinAndNotTheAbsenceOfOne checks the sweep list a
// scenario ranges over: every pin the configuration accepts, and never
// TierDetect, which is not a tier but the absence of a pin.
func TestAllTierPins_AreEveryPinAndNotTheAbsenceOfOne(t *testing.T) {
	pins := AllTierPins()

	if slices.Contains(pins, TierDetect) {
		t.Errorf("AllTierPins carries TierDetect: %v", pins)
	}
	for _, pin := range pins {
		if _, ok := edition.ParseTier(pin.String()); !ok {
			t.Errorf("AllTierPins carries %q, which the binary's own parser refuses", pin)
		}
		if err := (ServerConfig{Tier: pin}).normalized().validate(); err != nil {
			t.Errorf("AllTierPins carries %q, which the harness refuses: %v", pin, err)
		}
	}
	if want := []TierPin{TierFree, TierPremium, TierUltimate}; !slices.Equal(pins, want) {
		t.Errorf("AllTierPins = %v, want %v", pins, want)
	}
}

// TestPrivateSessionNumber_ReadsTheNumberOffTheKey checks that a private
// session's label and its key agree, so a reader holding one can find the
// other.
func TestPrivateSessionNumber_ReadsTheNumberOffTheKey(t *testing.T) {
	cases := []struct {
		name string
		key  string
		want int64
	}{
		{name: "shared", key: "dynamic|default|full|none|stdio|exclude=", want: 0},
		{name: "private", key: "dynamic|default|full|none|stdio|exclude=|private=7", want: 7},
		{name: "unparseable", key: "dynamic|default|full|none|stdio|exclude=|private=many", want: 0},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if number := privateSessionNumber(testCase.key); number != testCase.want {
				t.Errorf("privateSessionNumber(%q) = %d, want %d", testCase.key, number, testCase.want)
			}
		})
	}
}

// TestAcceptElicitation_AnswersWithAnEmptyAcceptance pins what the
// auto-accepting policy sends back.
//
// Empty content is deliberate: the only request this policy exists for is the
// confirmation a destructive action raises, which reads no field back. A flow
// that needs values gets a scripted responder instead, and a policy that
// invented values here would answer it with the wrong ones silently.
func TestAcceptElicitation_AnswersWithAnEmptyAcceptance(t *testing.T) {
	result, err := acceptElicitation(context.Background(), &mcp.ElicitRequest{})
	if err != nil {
		t.Fatalf("acceptElicitation() error = %v, want nil", err)
	}
	if result.Action != "accept" {
		t.Errorf("action = %q, want accept", result.Action)
	}
	if len(result.Content) != 0 {
		t.Errorf("content = %v, want it empty", result.Content)
	}
}

// TestSettingsWith_ChangesOneValueAndLeavesTheOriginal checks that a session
// given its own credential does not change the credential every other session
// inherits.
func TestSettingsWith_ChangesOneValueAndLeavesTheOriginal(t *testing.T) {
	original := testSettings(map[string]string{envGitLabURL: "https://gitlab.test", envGitLabToken: "first"})

	changed := original.with(envGitLabToken, "second")

	if original.get(envGitLabToken) != "first" {
		t.Errorf("the original settings now carry %q", original.get(envGitLabToken))
	}
	if changed.get(envGitLabToken) != "second" {
		t.Errorf("the copy carries %q, want second", changed.get(envGitLabToken))
	}
	if changed.get(envGitLabURL) != "https://gitlab.test" {
		t.Errorf("the copy lost the instance: %q", changed.get(envGitLabURL))
	}
}

// TestWaitForChildren_OneThatWouldNotStop_IsNamedInTheLog covers the wait that
// stands between the cancel and the two deletions that follow it.
//
// closeSessions removes the session root and the built binary the moment this
// returns, and both of those are files a child is still using: the root is its
// home and working directory, and the binary is what it is executing. So the
// wait has to end when the children have been collected and has to end anyway
// when one of them will not stop, and a child that outlasted the budget has to
// be named, since that is the only record anything keeps of it.
//
// Driven with fabricated processes and a budget of milliseconds: what is under
// test is which channel states end the wait and what the line says, not how
// long the real thirty seconds is.
func TestWaitForChildren_OneThatWouldNotStop_IsNamedInTheLog(t *testing.T) {
	collected := make(chan struct{})
	close(collected)

	cases := []struct {
		name     string
		procs    []*serverProcess
		named    []string
		unwanted []string
	}{
		{
			name: "every child collected",
			procs: []*serverProcess{
				{label: "never-started"},
				{label: "collected", exited: collected},
			},
			unwanted: []string{"still running", "never-started", "collected"},
		},
		{
			name: "one child wedged",
			procs: []*serverProcess{
				{label: "collected", exited: collected},
				{label: "wedged", exited: make(chan struct{})},
			},
			named:    []string{"still running", "wedged"},
			unwanted: []string{"collected"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			logged := captureLog(t)

			const budget = 20 * time.Millisecond
			// A ceiling far above the budget rather than just above it: what
			// would fail here is a wait that never ends, and a tight bound
			// would fail on a loaded machine instead.
			const ceiling = 5 * time.Second

			started := time.Now()
			waitForChildren(testCase.procs, budget)
			if elapsed := time.Since(started); elapsed > ceiling {
				t.Fatalf("waitForChildren() took %s under a %s budget", elapsed, budget)
			}

			for _, want := range testCase.named {
				if !strings.Contains(logged.String(), want) {
					t.Errorf("the log does not mention %q: %s", want, logged.String())
				}
			}
			for _, unwanted := range testCase.unwanted {
				if strings.Contains(logged.String(), unwanted) {
					t.Errorf("the log mentions %q, which stopped: %s", unwanted, logged.String())
				}
			}
		})
	}
}

// TestSession_HTTPTransport_StartsAndAnswers checks that a session asking for
// HTTP gets one, rather than being silently downgraded to the transport the
// launcher finds easier.
//
// The two transports differ in who starts the child: over stdio the transport
// does, because the pipes are the process's own, and over HTTP the process has
// to be listening before a client can connect. A downgrade would be invisible
// from the test that asked, since every call would still work — against the
// wrong deployment shape.
func TestSession_HTTPTransport_StartsAndAnswers(t *testing.T) {
	inst := stubInstance(t)
	env := newEnv(t, inst)

	conn, err := env.session(ServerConfig{Transport: TransportHTTP})
	if err != nil {
		t.Fatalf("an HTTP session was refused: %v", err)
	}
	// This session is the test's own rather than the pool's, so nothing else
	// ends it: without this the child outlives the stub GitLab it was pointed
	// at and holds its port for the rest of the package.
	t.Cleanup(conn.close)
	if conn.cfg.Transport != TransportHTTP {
		t.Errorf("the session runs on %q, want %q: it was downgraded rather than refused",
			conn.cfg.Transport, TransportHTTP)
	}
	if len(conn.served.tools) == 0 {
		t.Error("the HTTP session listed no tool, so nothing reached the server over it")
	}
}

// TestSession_UnknownTransport_FailsTheTestThatAskedForIt checks that a
// transport the harness has no launcher for stops one test rather than being
// silently downgraded to one it has.
func TestSession_UnknownTransport_FailsTheTestThatAskedForIt(t *testing.T) {
	inst := stubInstance(t)
	env := newEnv(t, inst)

	_, err := env.session(ServerConfig{Transport: TransportKind("carrier pigeon")})

	if err == nil {
		t.Fatal("a session was started on a transport the harness has no launcher for")
	}
	if !strings.Contains(err.Error(), "unknown transport") {
		t.Errorf("the refusal is %q, want it to name the transport it does not know", err)
	}
}

// statusAnswer is the part of the server.status answer these tests read.
type statusAnswer struct {
	// Status is the diagnostic verdict.
	Status string `json:"status"`
	// GitLabURL is the instance the server was configured with.
	GitLabURL string `json:"gitlab_url"`
	// Authenticated says the server reached GitLab with its credential.
	Authenticated bool `json:"authenticated"`
}

// TestSession_RealBinaryOnEverySurface_ServesTheAssemblersCatalogAndAnswers is
// the whole of what this step delivers, exercised end to end.
//
// For each of the three surfaces it starts the real binary, compares what the
// session serves with what tools.SharedMetaCatalog, tools.SharedIndividualCatalog
// and dynamiccatalog.Build say it should, and then makes one call by canonical
// action ID. The call goes through the projection, so each surface sends its
// own spelling: gitlab_execute_action with server.status, gitlab_server with
// status, and gitlab_server_status with nothing.
//
// The GitLab behind it is the stub, which answers only what the server asks at
// startup and what the status action reads, so the test needs no instance and
// no credential.
func TestSession_RealBinaryOnEverySurface_ServesTheAssemblersCatalogAndAnswers(t *testing.T) {
	inst := stubInstance(t)

	for _, surface := range AllSurfaces() {
		t.Run(string(surface), func(t *testing.T) {
			env := newEnv(t, inst)
			// Private, because the stub GitLab behind this instance is closed
			// when the test ends and a pooled session would outlive it.
			session := env.Session(ServerConfig{Surface: surface, Private: true})

			if len(session.Tools()) == 0 {
				t.Fatal("the session lists no tools at all")
			}
			if !session.Serves("server.status") {
				t.Fatalf("the %s session does not serve server.status", surface)
			}

			answer := Do[statusAnswer](session, "server.status", nil)
			if !answer.Authenticated {
				t.Errorf("the server reports it is not authenticated: %+v", answer)
			}
			// A prefix, because the server reports the API base it built from
			// the instance rather than the instance itself.
			if !strings.HasPrefix(answer.GitLabURL, inst.facts.URL) {
				t.Errorf("gitlab_url = %q, want it to name the instance the harness pointed it at, %q", answer.GitLabURL, inst.facts.URL)
			}
			if answer.Status == "" {
				t.Errorf("the status answer carries no status: %+v", answer)
			}
		})
	}
}

// TestSession_UnservableAction_IsRefusedBeforeItIsSent checks the three
// pre-flight refusals, which exist because each of them produces a failure
// that reads as something else once the call has gone out.
func TestSession_UnservableAction_IsRefusedBeforeItIsSent(t *testing.T) {
	inst := stubInstance(t)
	env := newEnv(t, inst)
	session := env.Session(ServerConfig{Surface: SurfaceIndividual, Private: true})

	cases := []struct {
		name string
		id   ActionID
		want string
	}{
		{name: "not in the catalog", id: "not_a_domain.not_an_action", want: "no action"},
		{name: "shadowed individual name", id: "repository.file_history", want: "not servable on the individual surface"},
		{name: "no individual tool", id: "server.health_check", want: "not servable on the individual surface"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := session.resolve(testCase.id, nil, false)
			if err == nil {
				t.Fatalf("%s resolved to a call on the individual surface", testCase.id)
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Errorf("the refusal is %q, want it to mention %q", err, testCase.want)
			}
		})
	}
}

// TestSession_ReadOnlyMode_WithholdsTheWritesAndSaysSo checks a protective
// mode end to end: the server registers a narrowed surface, the session's
// served-set check accepts it, and a call to something the mode removed is
// refused before it is sent, naming the mode.
func TestSession_ReadOnlyMode_WithholdsTheWritesAndSaysSo(t *testing.T) {
	inst := stubInstance(t)
	env := newEnv(t, inst)
	session := env.Session(ServerConfig{Surface: SurfaceIndividual, Mode: ModeReadOnly, Private: true})

	if !session.Serves("project.get") {
		t.Error("the read-only session does not serve project.get, which reads")
	}
	if session.Serves("project.delete") {
		t.Fatal("the read-only session serves project.delete")
	}
	if slices.Contains(session.Tools(), "gitlab_project_delete") {
		t.Error("the read-only session lists gitlab_project_delete")
	}

	_, err := session.resolve("project.delete", map[string]any{"project_id": "group/project"}, true)
	if err == nil {
		t.Fatal("project.delete resolved on a read-only session")
	}
	if !strings.Contains(err.Error(), "read-only mode") {
		t.Errorf("the refusal is %q, want it to name the mode that removed the action", err)
	}
}

// TestSession_Actions_ListsWhatServesAnswersFor checks that the served set a
// test compares a listing against is the same answer Serves gives, sorted and
// with the mode's removals applied.
func TestSession_Actions_ListsWhatServesAnswersFor(t *testing.T) {
	inst := stubInstance(t)
	env := newEnv(t, inst)
	session := env.Session(ServerConfig{Surface: SurfaceDynamic, Mode: ModeReadOnly, Private: true})

	actions := session.Actions()
	if len(actions) == 0 {
		t.Fatal("the session serves no action at all")
	}
	if !slices.IsSorted(actions) {
		t.Error("Actions() is not sorted")
	}
	for _, id := range actions {
		if !session.Serves(id) {
			t.Errorf("Actions() lists %s, which Serves denies", id)
		}
	}
	if session.Serves("project.delete") {
		t.Error("the read-only session serves project.delete")
	}
	if slices.Contains(actions, "project.delete") {
		t.Error("the read-only session lists project.delete")
	}
	if !slices.Contains(actions, "project.get") {
		t.Error("the read-only session does not list project.get, which reads")
	}
}

// TestWithheld_ReadOnlyMode_IsDeclinedOnEverySurface drives the verb that
// sends a call the session was configured not to serve, against the real
// binary in read-only mode on all three surfaces.
//
// Each shape is what a client of that surface would be told: the dynamic
// dispatcher and the meta tool both name the action as withheld and say by
// whom, the meta tool before its schema refuses an action its enum no longer
// lists (issue 1282), and the individual surface never registered the tool.
// The refusal never reaches GitLab, which is why the stub behind this test
// can answer it.
func TestWithheld_ReadOnlyMode_IsDeclinedOnEverySurface(t *testing.T) {
	inst := stubInstance(t)

	cases := []struct {
		surface Surface
		want    string
	}{
		{surface: SurfaceDynamic, want: "configured to withhold it"},
		{surface: SurfaceMeta, want: "configured to withhold it"},
		{surface: SurfaceIndividual, want: "unknown tool"},
	}
	for _, testCase := range cases {
		t.Run(string(testCase.surface), func(t *testing.T) {
			env := newEnv(t, inst)
			session := env.Session(ServerConfig{Surface: testCase.surface, Mode: ModeReadOnly, Private: true})

			said := Withheld(session, "project.delete", map[string]any{"project_id": "group/project"})

			if !strings.Contains(said, testCase.want) {
				t.Errorf("the %s surface declined with %q, want it to say %q", testCase.surface, said, testCase.want)
			}
		})
	}
}

// TestSession_ReadAPICredential_IsServedWhatReadAPIReachesByTheBinary checks
// the narrowing end to end: a token carrying read_api and not api is served
// what read_api reaches by the binary whatever the session asked for, the
// served set the assemblers predict with NarrowToTokenScope is what
// tools/list says, and the session records the narrowing beside its mode, the
// default one, since the narrowing is the credential's and not an operator's
// mode: it serves package.download, which writes a file on the server's
// machine, and withholds template.lint, which reads and which GitLab refuses
// read_api.
//
// The child is told nothing about the narrowing. GITLAB_MCP_READ_ONLY is what
// was asked for, which is false, so a served set that matches is the binary's
// own reading of the token's scopes and not the harness's.
func TestSession_ReadAPICredential_IsServedWhatReadAPIReachesByTheBinary(t *testing.T) {
	inst := instanceForStub(t, startScopedStubGitLab(t, []string{"read_api"}))
	env := newEnv(t, inst)
	session := env.Session(ServerConfig{Surface: SurfaceDynamic, Private: true})

	if got := session.Mode(); got != ModeDefault || !session.ReadAPIOnly() {
		t.Fatalf("a read_api session is recorded in %s mode, read_api only %t; want %s and true", got, session.ReadAPIOnly(), ModeDefault)
	}
	if session.Serves("project.delete") || session.Serves("template.lint") {
		t.Error("the narrowed session serves project.delete or template.lint, which GitLab refuses read_api")
	}
	if !session.Serves("project.get") || !session.Serves("package.download") {
		t.Error("the narrowed session does not serve project.get or package.download, which read_api reaches")
	}

	said := Withheld(session, "project.delete", map[string]any{"project_id": "group/project"})
	if !strings.Contains(said, "GitLab requires the api scope") {
		t.Errorf("the refusal does not name the scope the credential lacks: %q", said)
	}
}

// startScopedStubGitLab serves what the plain stub serves, plus a token whose
// scopes are the given ones, so the server narrows itself from them.
func startScopedStubGitLab(t *testing.T, scopes []string) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		writeStubJSON(w, map[string]any{"version": "18.0.0", "revision": "abcdef", "enterprise": false})
	})
	mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, _ *http.Request) {
		writeStubJSON(w, map[string]any{"id": 7, "username": "harness", "name": "Harness", "is_admin": false})
	})
	mux.HandleFunc("/api/v4/personal_access_tokens/self", func(w http.ResponseWriter, _ *http.Request) {
		writeStubJSON(w, map[string]any{"id": 11, "name": "narrow", "scopes": scopes, "active": true})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

// otherUserToken is a credential that is not the run's own, for the tests of
// a session given a token of its own.
const otherUserToken = "glpat-harness-other-user"

// TestSession_OtherUsersToken_IsServedTheTierThatTokenCanRead checks that a
// session given another user's token is held to the catalog the binary
// builds for that token, and not to the run's.
//
// The license endpoint answers administrators only. The run's own token is
// an administrator's and the instance is Ultimate to it; the other token is
// refused there and the binary, reading no license, serves it the Free
// catalog. The served-set check passes only if the harness asked the same
// question with the same token, which is what a licensed Docker run found it
// did not: it expected every licensed group and the server registered none.
func TestSession_OtherUsersToken_IsServedTheTierThatTokenCanRead(t *testing.T) {
	inst := instanceForStub(t, startPerTokenStubGitLab(t))
	if !inst.facts.Tier.IsEnterprise() {
		t.Fatalf("the run's own token sees tier %s, want a licensed one", inst.facts.Tier)
	}
	env := newEnv(t, inst)
	session := env.Session(ServerConfig{Surface: SurfaceMeta, Token: otherUserToken, Private: true})

	if got := session.Tier(); got != edition.Free {
		t.Errorf("the other user's session detected tier %s, want %s: the license endpoint refused its token", got, edition.Free)
	}
	if licensed := licensedActionFor(t, inst); session.Serves(licensed) {
		t.Errorf("the other user's session serves %s, which its Free catalog cannot have", licensed)
	}
	if !session.Serves("project.get") {
		t.Error("the other user's session does not serve project.get, which every tier has")
	}
	if got := session.Mode(); got != ModeDefault {
		t.Errorf("the other user's session is recorded in %s mode, want %s: its token can write", got, ModeDefault)
	}
}

// startPerTokenStubGitLab serves an Ultimate license to the run's own token
// and refuses it to any other, the way GitLab answers an administrator and
// everybody else; both tokens are write-capable and neither's scopes are
// published, so only the tier separates what the two are served.
func startPerTokenStubGitLab(t *testing.T) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/version", func(w http.ResponseWriter, _ *http.Request) {
		writeStubJSON(w, map[string]any{"version": "18.0.0", "revision": "abcdef", "enterprise": true})
	})
	mux.HandleFunc("/api/v4/user", func(w http.ResponseWriter, req *http.Request) {
		admin := req.Header.Get("PRIVATE-TOKEN") == stubToken
		writeStubJSON(w, map[string]any{"id": 7, "username": "harness", "name": "Harness", "is_admin": admin})
	})
	mux.HandleFunc("/api/v4/license", func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("PRIVATE-TOKEN") != stubToken {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		writeStubJSON(w, map[string]any{"id": 1, "plan": "ultimate"})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

// TestSession_DestructiveWithoutConfirmation_IsRefusedByTheServer checks the
// refusal verb against the real binary.
//
// The confirmation guard runs before the handler, so the call never reaches
// GitLab and the stub behind this test is never asked to delete anything. That
// is also why this is the one end-to-end assertion about a mutating action
// that a test with no GitLab can make.
func TestSession_DestructiveWithoutConfirmation_IsRefusedByTheServer(t *testing.T) {
	inst := stubInstance(t)
	env := newEnv(t, inst)
	// ElicitationNone, so the client advertises no way to prompt and the
	// server fails closed rather than asking.
	session := env.Session(ServerConfig{Surface: SurfaceIndividual, Elicitation: ElicitationNone, Private: true})

	text := Refused(session, "project.delete", map[string]any{"project_id": "group/project"},
		FailureNeedsConfirmation, WithoutConfirmation())

	if !strings.Contains(text, "confirm=true") {
		t.Errorf("the refusal does not tell the caller how to proceed: %q", text)
	}
}

// TestSession_ActionAboveThePackagesRequirement_IsRefused checks the tier
// ceiling, which is the runtime half of the rule the static gate enforces.
//
// A package that declared no license may call Free actions only. Without this
// the same test would pass on a licensed runtime and fail on an unlicensed
// one, and a suite whose verdict depends on which runtime ran it is not a
// gate.
func TestSession_ActionAboveThePackagesRequirement_IsRefused(t *testing.T) {
	inst := stubInstance(t)
	// Pretend the instance is licensed while the package still is not: that is
	// exactly the case the ceiling exists for, and the one a Docker run on an
	// EE image produces.
	inst.facts.Tier = edition.Ultimate
	env := newEnv(t, inst)
	session := env.Session(ServerConfig{Private: true})

	licensed := licensedActionFor(t, inst)
	if _, err := session.resolve(licensed, nil, false); err == nil {
		t.Fatalf("%s resolved for a package that declared no license", licensed)
	} else if !strings.Contains(err.Error(), "runs on free") {
		t.Errorf("the refusal is %q, want it to name the ceiling the package runs under", err)
	}
}

// licensedActionFor returns one action the Ultimate catalog has and the Free
// one does not, so the ceiling test names a real action rather than a made-up
// one.
func licensedActionFor(t *testing.T, inst *instance) ActionID {
	t.Helper()

	ultimate, err := newProjection(edition.Ultimate, inst.client.IsGitLabDotCom())
	if err != nil {
		t.Fatalf("building the Ultimate projection: %v", err)
	}
	free, err := newProjection(edition.Free, inst.client.IsGitLabDotCom())
	if err != nil {
		t.Fatalf("building the Free projection: %v", err)
	}
	for id, action := range ultimate.actions {
		if action.minimumTier == edition.Free {
			continue
		}
		if _, inFree := free.lookup(id); !inFree {
			return id
		}
	}
	t.Fatal("the Ultimate catalog carries no action the Free one lacks")
	return ""
}

// TestSession_FineGrainedPhase_HoldsThePhaseTheReleaseDecides walks the
// verdicts: a classic session is no fine-grained one; on the recorded release
// phase B is right and anything else is not, the listing-only state included;
// on the prerelease after it the grant deciding the listing alone is right,
// and phase B or phase A is not; elsewhere phase A for want of a recorded
// release is right, and phase B, the listing-only state or phase A for any
// other reason is not.
func TestSession_FineGrainedPhase_HoldsThePhaseTheReleaseDecides(t *testing.T) {
	table := actiongrants.Table()
	recorded := table.Version
	next := nextPrereleaseOf(t, table.Bucket)
	const outsideVersion = "18.0.0"
	empty := finegrained.Grant{Scopes: []finegrained.Scope{}}
	granted := actiongrants.Build(true, finegrained.Reading{Grant: empty, Version: recorded})
	listingOnly := actiongrants.Build(true, finegrained.Reading{Grant: empty, Version: next})
	outside := actiongrants.Build(true, finegrained.Reading{Grant: empty, Version: outsideVersion})
	unreadable := actiongrants.Build(true, finegrained.Reading{Fallback: finegrained.FallbackVersionUnreadable})
	if !listingOnly.ListingOnly() {
		t.Fatalf("a grant read on %s is not judged for the listing alone, so the listing-only cases test nothing", next)
	}

	both := FineGrainedJudgement{Listing: true, Calls: true}
	listing := FineGrainedJudgement{Listing: true}
	cases := []struct {
		name, version string
		authority     *finegrained.Authority
		want          FineGrainedJudgement
		problem       string
	}{
		{name: "a classic session", version: recorded, problem: "classic"},
		{name: "phase B on the recorded release", version: recorded, authority: granted, want: both},
		{name: "phase A on the recorded release", version: recorded, authority: unreadable, want: both, problem: "was not evaluated"},
		{name: "the listing alone on the recorded release", version: recorded, authority: listingOnly, want: both, problem: "was not evaluated"},
		{name: "the listing alone on the next prerelease", version: next, authority: listingOnly, want: listing},
		{name: "phase B on the next prerelease", version: next, authority: granted, want: listing, problem: "alone"},
		{name: "phase A on the next prerelease", version: next, authority: unreadable, want: listing, problem: "alone"},
		{name: "phase A outside the record", version: outsideVersion, authority: outside},
		{name: "phase B outside the record", version: outsideVersion, authority: granted, problem: "does not record"},
		{name: "the listing alone outside the record", version: outsideVersion, authority: listingOnly, problem: "does not record"},
		{name: "phase A for another reason outside the record", version: outsideVersion, authority: unreadable, problem: "does not record"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Session{env: &Env{inst: &instance{facts: runtimeFacts{Version: tc.version}}}, conn: &sessionConn{authority: tc.authority}}
			got, problem := s.FineGrainedPhase()
			if got != tc.want {
				t.Errorf("judgement = %+v, want %+v", got, tc.want)
			}
			if (tc.problem == "") != (problem == "") || !strings.Contains(problem, tc.problem) {
				t.Errorf("problem = %q, want one mentioning %q", problem, tc.problem)
			}
		})
	}
}

// TestSession_In_SubtestEnv_AttributesTheCallsToTheSubtest checks the handle a
// subtest is given on its parent's session: the same server, with the calls
// made through it recorded under the subtest and none under the parent.
func TestSession_In_SubtestEnv_AttributesTheCallsToTheSubtest(t *testing.T) {
	env := newEnv(t, offlineInstance())
	session := inProcessSession(t, env, newReadAndCompleteStub())

	var sameServer bool
	var tests []string
	env.Run("case", func(e *Env) {
		in := session.In(e)
		sameServer = in.conn == session.conn
		in.ReadResource(watchedURI)
		for _, line := range e.recorder.finish(&capturedReporter{}, e2ecalls.StatusPassed) {
			if call, isCall := line.(*e2ecalls.Call); isCall && call.Method == methodReadResource {
				tests = append(tests, call.Test)
			}
		}
	})

	if !sameServer {
		t.Error("In() handed the subtest a handle on another server than the parent's")
	}
	if !slices.Equal(tests, []string{t.Name() + "/case"}) {
		t.Errorf("the subtest recorded reads attributed to %v, want one attributed to the subtest", tests)
	}
	if lines := env.recorder.finish(&capturedReporter{}, e2ecalls.StatusPassed); len(lines) != 0 {
		t.Errorf("the parent recorded %d lines for a call its subtest made", len(lines))
	}
}

// TestSession_In_AnotherInstancesEnv_FailsTheTest checks the refusal of a
// handle on a server for a test of another instance, whose calls would be
// recorded against a GitLab the server never talks to.
func TestSession_In_AnotherInstancesEnv_FailsTheTest(t *testing.T) {
	out := runFatalCase(t, "session handed to another instance")

	if !strings.Contains(out, "belongs to another instance than the test it was handed to") {
		t.Errorf("the child printed:\n%s\nwant the refusal naming the other instance", out)
	}
}

// nextPrereleaseOf spells the prerelease of the release right after a
// major.minor bucket, the one version outside the record whose grant decides
// the listing.
func nextPrereleaseOf(t *testing.T, bucket string) string {
	t.Helper()
	next := e2erelease.NextPrerelease(bucket)
	if next == "" {
		t.Fatalf("the table's bucket %q is not a major.minor", bucket)
	}
	return next
}
