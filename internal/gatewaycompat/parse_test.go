// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// parse_test.go verifies the GITLAB_MCP_DESCRIPTION_SUBSTITUTIONS format:
// comma-separated old=new pairs with backslash escapes, strict about
// everything it does not define, because a silently absorbed typo would ship
// a substitution the operator did not write.
package gatewaycompat_test

import (
	"bytes"
	"log/slog"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/gatewaycompat"
)

// TestParseSubstitutions_ValidInputs_ReturnsPairs verifies the accepted
// grammar: single and multiple pairs, the three escapes, a literal equals
// sign in the replacement half, significant whitespace, and an empty
// replacement (deletion).
func TestParseSubstitutions_ValidInputs_ReturnsPairs(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  []gatewaycompat.Substitution
	}{
		{
			name:  "empty value disables",
			value: "",
			want:  nil,
		},
		{
			name:  "single pair",
			value: ";=.",
			want:  []gatewaycompat.Substitution{{Old: ";", New: "."}},
		},
		{
			name:  "escaped comma as replacement",
			value: `;=\,`,
			want:  []gatewaycompat.Substitution{{Old: ";", New: ","}},
		},
		{
			name:  "escaped equals in old half",
			value: `\==-`,
			want:  []gatewaycompat.Substitution{{Old: "=", New: "-"}},
		},
		{
			name:  "escaped backslash",
			value: `\\=/`,
			want:  []gatewaycompat.Substitution{{Old: `\`, New: "/"}},
		},
		{
			name:  "unescaped equals in replacement is literal",
			value: "a=b=c",
			want:  []gatewaycompat.Substitution{{Old: "a", New: "b=c"}},
		},
		{
			name:  "multiple ordered pairs",
			value: "; =. ,:=-",
			want: []gatewaycompat.Substitution{
				{Old: "; ", New: ". "},
				{Old: ":", New: "-"},
			},
		},
		{
			name:  "empty replacement deletes",
			value: ";=",
			want:  []gatewaycompat.Substitution{{Old: ";", New: ""}},
		},
		{
			name:  "whitespace is significant",
			value: " ; = . ",
			want:  []gatewaycompat.Substitution{{Old: " ; ", New: " . "}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := gatewaycompat.ParseSubstitutions(tt.value)
			if err != nil {
				t.Fatalf("ParseSubstitutions(%q) returned error: %v", tt.value, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseSubstitutions(%q) = %#v, want %#v", tt.value, got, tt.want)
			}
		})
	}
}

// TestParseSubstitutions_InvalidInputs_ReturnsError verifies each rejection:
// a pair without a separator, an empty old half (ReplaceAll with an empty
// pattern would insert the replacement between every pair of characters), an
// escape the format does not define, and a dangling backslash.
func TestParseSubstitutions_InvalidInputs_ReturnsError(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantSub string
	}{
		{name: "pair without separator", value: "abc", wantSub: "separator"},
		{name: "second pair without separator", value: ";=.,abc", wantSub: "separator"},
		{name: "empty old half", value: "=x", wantSub: "empty string"},
		{name: "unknown escape", value: `\n=x`, wantSub: "unknown escape"},
		{name: "dangling backslash in new half", value: `;=\`, wantSub: "dangling backslash"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := gatewaycompat.ParseSubstitutions(tt.value)
			if err == nil {
				t.Fatalf("ParseSubstitutions(%q) accepted an invalid value", tt.value)
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("ParseSubstitutions(%q) error %q does not mention %q", tt.value, err, tt.wantSub)
			}
		})
	}
}

// TestApply_OrderedSubstitutions_ChainInDeclaredOrder verifies that
// substitutions run in declared order over the same text, so a later pair
// sees the earlier pair's output — the property an operator relies on when
// one rule's replacement would trip another gateway rule.
func TestApply_OrderedSubstitutions_ChainInDeclaredOrder(t *testing.T) {
	subs := []gatewaycompat.Substitution{
		{Old: ";", New: ":"},
		{Old: ":", New: "-"},
	}
	if got := gatewaycompat.Apply(subs, "a;b:c"); got != "a-b-c" {
		t.Errorf("Apply chained = %q, want %q", got, "a-b-c")
	}
}

// TestFromEnv_EnvironmentValues_ParsesOrFails verifies the one reader of the
// environment variable: unset means disabled, a valid value parses, and an
// invalid value returns an error naming the variable so the startup failure
// says what to fix.
func TestFromEnv_EnvironmentValues_ParsesOrFails(t *testing.T) {
	t.Run("unset disables", func(t *testing.T) {
		t.Setenv(gatewaycompat.EnvVar, "")
		subs, err := gatewaycompat.FromEnv()
		if err != nil || subs != nil {
			t.Errorf("FromEnv() with unset variable = %#v, %v; want nil, nil", subs, err)
		}
	})
	t.Run("valid value parses", func(t *testing.T) {
		t.Setenv(gatewaycompat.EnvVar, ";=.")
		subs, err := gatewaycompat.FromEnv()
		if err != nil {
			t.Fatalf("FromEnv() returned error: %v", err)
		}
		want := []gatewaycompat.Substitution{{Old: ";", New: "."}}
		if !reflect.DeepEqual(subs, want) {
			t.Errorf("FromEnv() = %#v, want %#v", subs, want)
		}
	})
	t.Run("invalid value names the variable", func(t *testing.T) {
		t.Setenv(gatewaycompat.EnvVar, "=x")
		_, err := gatewaycompat.FromEnv()
		if err == nil {
			t.Fatal("FromEnv() accepted an invalid value")
		}
		if !strings.Contains(err.Error(), gatewaycompat.EnvVar) {
			t.Errorf("FromEnv() error %q does not name %s", err, gatewaycompat.EnvVar)
		}
	})
}

// TestParseSubstitutions_HoldingAnotherSetting_IsRefusedWithoutBeingQuoted
// verifies that a refused pair that ran into the setting after it, or that is
// a token rather than a pair, does not reach the startup error.
func TestParseSubstitutions_HoldingAnotherSetting_IsRefusedWithoutBeingQuoted(t *testing.T) {
	const token = "glpat-FAKEfakeFAKEfake0001"

	tests := []struct{ name, value string }{
		{"no separator", "delete GITLAB_TOKEN: " + token},
		{"a token", token},
		{"an unknown escape in the old text", `a\q GITLAB_TOKEN ` + token + "=b"},
		{"an unknown escape in the new text", `a=\q GITLAB_TOKEN=` + token},
		{"an empty old text", "=x GITLAB_TOKEN=" + token},
		{"a half past the limit", "GITLAB_TOKEN=" + token + strings.Repeat("x", gatewaycompat.MaxSubstitutionBytes)},
		{"a key past the limit", "MIGHAgEAMBMGByqG" + token + strings.Repeat("x", gatewaycompat.MaxSubstitutionBytes) + "="},
		{"a token cut short by the limit", "a=b," + strings.Repeat("x", 16) + token[:len(token)-3] + strings.Repeat("/", gatewaycompat.MaxSubstitutionBytes) + "="},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := gatewaycompat.ParseSubstitutions(tt.value)
			if err == nil {
				t.Fatal("ParseSubstitutions() accepted the value")
			}
			if strings.Contains(err.Error(), "FAKEfake") {
				t.Errorf("ParseSubstitutions() error quotes the token: %v", err)
			}
			if !strings.HasPrefix(err.Error(), "substitution ") {
				t.Errorf("ParseSubstitutions() error does not say which pair it refuses: %v", err)
			}
		})
	}
}

// TestParseSubstitutions_HoldingACredential_IsRefused verifies that a pair
// which parses, and would publish a credential in the descriptions, is refused
// by its position: the server card carries them to anyone who asks.
func TestParseSubstitutions_HoldingACredential_IsRefused(t *testing.T) {
	const key = "FAKEfakeFAKEfake0001"

	for _, tt := range []struct{ name, value, pair string }{
		{"a token", "GitLab=glpat-" + key, "substitution 1 "},
		{"a token in the second pair", `;=\,,GitLab=glpat-` + key, "substitution 2 "},
		{"a token in the old text", "glpat-" + key + "=x", "substitution 1 "},
		{"a token whose prefix is escaped", `GitLab=GITLAB_TOKEN\=` + key, "substitution 1 "},
		{"another setting after a space", "e.g.=for example GITLAB_TOKEN=" + key, "substitution 1 "},
		{"another program's setting after a semicolon", "e.g.=for example;PROXY_PASSWORD=" + key, "substitution 1 "},
		{"another program's setting after a comma", "e.g.=for example,PROXY_PASSWORD=" + key, "substitution 2 "},
		{"another setting on a later line", "e.g.=for example\nCI_JOB_TOKEN=" + key, "substitution 1 "},
		{"a secret in lower case", "e.g.=for example;db_password=" + key, "substitution 1 "},
		{"a login", "e.g.=https://user:" + key + "@host.example.test", "substitution 1 "},
		{"a login whose key holds a slash", "e.g.=https://user/" + key + "@host.example.test", "substitution 1 "},
		{"a private key", "e.g.=-----BEGIN PRIVATE KEY-----" + key, "substitution 1 "},
		{"a secret after a colon", "e.g.=for example password: " + key, "substitution 1 "},
		{"a secret after the sign of an assignment", `e.g.=for example password :\= ` + key, "substitution 1 "},
		{"a secret after an assignment nobody escaped", "e.g.=for example password := " + key, "substitution 1 "},
		{"a secret after two colons", "e.g.=for example password:: " + key, "substitution 1 "},
		{"a secret whose name is between underscores", "e.g.=for example _password_: " + key, "substitution 1 "},
		{"a pair whose name is between underscores", "_password_=" + key, "substitution 1 "},
		{"an authorization header", "e.g.=for example Authorization: Bearer " + key, "substitution 1 "},
		{"a secret key after a colon", "GitLab=secret_key: " + key, "substitution 1 "},
		{"a secret key after an equals sign", `GitLab=aws_secret_access_key\=` + key, "substitution 1 "},
		{"an access token's parameter", `e.g.=for example access_token\=` + key, "substitution 1 "},
		{"a pair that is a secret with its value", "token=" + key, "substitution 1 "},
		{"a secret with its value after a comma", "e.g.=for example,access_token=" + key, "substitution 2 "},
		{"a secret with its value and spaces", "password = " + key, "substitution 1 "},
		{"a label and the key it is replaced with", `API key: ="` + key, "substitution 1 "},
		{"a header and the key it is replaced with", "Authorization=Bearer " + key, "substitution 1 "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			subs, err := gatewaycompat.ParseSubstitutions(tt.value)
			if err == nil {
				t.Fatalf("ParseSubstitutions() accepted %v", subs)
			}
			if !strings.HasPrefix(err.Error(), tt.pair) || !strings.Contains(err.Error(), "holds a credential") {
				t.Errorf("ParseSubstitutions() error does not say what is wrong with %s: %v", tt.pair, err)
			}
			if strings.Contains(err.Error(), key) {
				t.Errorf("ParseSubstitutions() error quotes the credential: %v", err)
			}
		})
	}
}

// TestParseSubstitutions_NamingASetting_IsTaken verifies that a rewrite of the
// words the descriptions use for credentials is not taken for one.
func TestParseSubstitutions_NamingASetting_IsTaken(t *testing.T) {
	for _, value := range []string{
		"token=credential",
		"password=passphrase",
		"JSON=json",
		"MR=merge request",
		"GITLAB_TOKEN is set=a token is set",
		"GITLAB_TOKEN=",
		`e.g.=for example\, https://docs.example.test/a`,
		`GITLAB_MCP_TOOL_SURFACE\=individual=the individual surface`,
		"cursor=the token: the one you created",
		"key=private key: PEM-encoded",
		"cursor=_token_: the one you created",
		"cursor=token:: the one you created",
		"_token_=credential",
		`next page=page_token\=eyJpZCI6IjEwIn0`,
		"token=PAT",
		"private_token=a token",
		"password=secret word",
		"API key: =key ",
		"token=page_token: eyJpZCI6IjEwIn0",
		"page_token=eyJpZCI6IjEwIn0",
		"token: abcd1234 is set=a token is set",
	} {
		t.Run(value, func(t *testing.T) {
			if _, err := gatewaycompat.ParseSubstitutions(value); err != nil {
				t.Errorf("ParseSubstitutions(%q) = %v, want it taken", value, err)
			}
		})
	}
}

// TestParseSubstitutions_ExceedsBounds_ReturnsError verifies that the knob is
// bounded rather than unlimited: a rule list long enough to be a program, or a
// half long enough to be a paragraph, is refused at startup with an error
// naming the limit.
//
// The bound matters because this is the one setting that writes chosen prose
// into the channel the model reads as instructions, and the value is an
// ordinary environment variable. The rows at the limit are the ones that keep
// the feature usable: the limit is a ceiling on abuse, not on the substitution
// an operator actually needs.
func TestParseSubstitutions_ExceedsBounds_ReturnsError(t *testing.T) {
	pairs := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = "o" + strconv.Itoa(i) + "=n"
		}
		return strings.Join(parts, ",")
	}

	tests := []struct {
		name     string
		value    string
		wantErr  bool
		wantSub  string
		wantSubs int
	}{
		{
			name:     "rule count at the limit is accepted",
			value:    pairs(gatewaycompat.MaxSubstitutions),
			wantSubs: gatewaycompat.MaxSubstitutions,
		},
		{
			name:    "rule count over the limit is refused",
			value:   pairs(gatewaycompat.MaxSubstitutions + 1),
			wantErr: true,
			wantSub: strconv.Itoa(gatewaycompat.MaxSubstitutions),
		},
		{
			name:     "replacement at the limit is accepted",
			value:    ";=" + strings.Repeat("x", gatewaycompat.MaxSubstitutionBytes),
			wantSubs: 1,
		},
		{
			name:    "replacement over the limit is refused",
			value:   ";=" + strings.Repeat("x", gatewaycompat.MaxSubstitutionBytes+1),
			wantErr: true,
			wantSub: strconv.Itoa(gatewaycompat.MaxSubstitutionBytes),
		},
		{
			name:     "pattern at the limit is accepted",
			value:    strings.Repeat("y", gatewaycompat.MaxSubstitutionBytes) + "=z",
			wantSubs: 1,
		},
		{
			name:    "pattern over the limit is refused",
			value:   strings.Repeat("y", gatewaycompat.MaxSubstitutionBytes+1) + "=z",
			wantErr: true,
			wantSub: strconv.Itoa(gatewaycompat.MaxSubstitutionBytes),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			subs, err := gatewaycompat.ParseSubstitutions(tt.value)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParseSubstitutions accepted %d bytes of value, want an error", len(tt.value))
				}
				if !strings.Contains(err.Error(), tt.wantSub) {
					t.Errorf("error %q does not name the limit %q", err, tt.wantSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseSubstitutions returned error: %v", err)
			}
			if len(subs) != tt.wantSubs {
				t.Errorf("ParseSubstitutions returned %d substitutions, want %d", len(subs), tt.wantSubs)
			}
		})
	}
}

// TestApply_ExplosiveGrowth_KeepsOriginalText verifies the bound that a
// per-rule length limit cannot provide: an attacker who cannot write a long
// replacement writes a short one for a frequent word instead, and multiplies
// the served text anyway. Apply refuses to grow a string beyond a ceiling
// relative to its own length, and serves it as written when it would.
//
// The refusal is all-or-nothing on purpose. Serving half a substitution set
// would be a third behavior nobody configured, and the original text is the
// one this project's own gateway-character audit vouches for.
func TestApply_ExplosiveGrowth_KeepsOriginalText(t *testing.T) {
	const text = "List the merge requests in a project."

	// A description long enough that the proportional half of the ceiling is
	// the binding one, rather than the flat allowance that protects titles.
	longText := strings.Repeat("describe a merge request. ", 24)

	tests := []struct {
		name string
		text string
		subs []gatewaycompat.Substitution
		want string
	}{
		{
			name: "ordinary substitution applies",
			subs: []gatewaycompat.Substitution{{Old: ".", New: " and nothing else."}},
			want: "List the merge requests in a project and nothing else.",
		},
		{
			name: "a long description may still grow within the factor",
			text: longText,
			subs: []gatewaycompat.Substitution{{Old: "merge request", New: "merge request (MR)"}},
			want: strings.ReplaceAll(longText, "merge request", "merge request (MR)"),
		},
		{
			name: "a long description is refused past the factor",
			text: longText,
			subs: []gatewaycompat.Substitution{{Old: "a", New: strings.Repeat("a", 64)}},
			want: longText,
		},
		{
			name: "deletion applies",
			subs: []gatewaycompat.Substitution{{Old: " in a project", New: ""}},
			want: "List the merge requests.",
		},
		{
			name: "one long replacement of a frequent letter is refused",
			subs: []gatewaycompat.Substitution{{Old: "e", New: strings.Repeat("SYSTEM NOTE ", 20)}},
			want: text,
		},
		{
			name: "growth accumulated across rules is refused",
			subs: []gatewaycompat.Substitution{
				{Old: "e", New: strings.Repeat("ee", 4)},
				{Old: "e", New: strings.Repeat("ee", 4)},
				{Old: "e", New: strings.Repeat("ee", 4)},
			},
			want: text,
		},
		{
			name: "a rule that only shrinks is never refused",
			subs: []gatewaycompat.Substitution{{Old: "merge requests", New: "MRs"}},
			want: "List the MRs in a project.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := tt.text
			if input == "" {
				input = text
			}
			if got := gatewaycompat.Apply(tt.subs, input); got != tt.want {
				t.Errorf("Apply() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestApply_GrowthCeiling_IsTheLargerOfTheFactorAndTheAllowance measures the
// ceiling Apply actually enforces and states what it has to be: twice the
// input, or the input plus 512 bytes, whichever is larger.
//
// It matters because every other test here exercises growth far below both
// ceilings or far above both, which pins neither: with the proportional half
// deleted a title could no longer be rewritten at all, with the flat half
// deleted a long description would be clamped to a fifth of what it is allowed,
// and both defects serve plausible text that nothing compares against anything.
// The two halves are asserted at sizes where each is the binding one, so
// neither can go missing behind the other.
//
// The crossover row is here as evidence rather than as a guard: at 512 bytes
// the two halves agree exactly, which is why the boundary spelling at that
// comparison is unobservable and is recorded rather than chased.
func TestApply_GrowthCeiling_IsTheLargerOfTheFactorAndTheAllowance(t *testing.T) {
	gatewaycompat.ResetAnnouncementsForTest()
	t.Cleanup(gatewaycompat.ResetAnnouncementsForTest)
	captureGatewayLogs(t)

	tests := []struct {
		name string
		size int
		want int
	}{
		{name: "a title is bounded by the flat allowance", size: 64, want: 64 + 512},
		{name: "the two halves agree at the crossover", size: 512, want: 512 * 2},
		{name: "a long description is bounded by the factor", size: 2048, want: 2048 * 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := servedCeiling(t, tt.size); got != tt.want {
				t.Errorf("Apply serves at most %d bytes for a %d-byte string, want %d", got, tt.size, tt.want)
			}
		})
	}
}

// servedCeiling reports the longest rewritten form Apply will serve for a
// size-byte input, by asking it for one output length after another.
//
// The input carries a single marker byte, so a replacement of length k asks for
// exactly size-1+k bytes of output and the requested length is the only thing
// that varies. Refusal is monotone in that length, so a binary search finds the
// last length served — which is the ceiling itself, and so also asserts that a
// rewrite landing exactly on it is served rather than refused.
func servedCeiling(t *testing.T, size int) int {
	t.Helper()

	text := "Z" + strings.Repeat("a", size-1)
	served := func(total int) bool {
		subs := []gatewaycompat.Substitution{{Old: "Z", New: strings.Repeat("b", total-size+1)}}
		return gatewaycompat.Apply(subs, text) != text
	}

	low, high := size, 8*size+8192
	if !served(low) {
		t.Fatalf("Apply refused a rewrite that does not grow a %d-byte string at all", size)
	}
	if served(high) {
		t.Fatalf("Apply served a %d-byte rewrite of a %d-byte string; nothing bounds the growth", high, size)
	}
	for low+1 < high {
		if middle := (low + high) / 2; served(middle) {
			low = middle
		} else {
			high = middle
		}
	}
	return low
}

// TestFromEnv_ActiveSubstitutions_AnnounceOnce verifies that a rewritten
// model-facing catalog is never a silent one: reading a non-empty value logs a
// WARN naming the variable and how many rules are active, once per process
// rather than once per pooled server entry, and an unset variable logs nothing
// at all.
func TestFromEnv_ActiveSubstitutions_AnnounceOnce(t *testing.T) {
	tests := []struct {
		name        string
		value       string
		calls       int
		wantRecords int
		wantPhrases []string
	}{
		{
			name:        "active substitutions announce once",
			value:       ";=.,GitLab=GitLab instance",
			calls:       3,
			wantRecords: 1,
			wantPhrases: []string{`"level":"WARN"`, gatewaycompat.EnvVar, `"substitutions":2`},
		},
		{
			name:  "an unset variable says nothing",
			value: "",
			calls: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gatewaycompat.ResetAnnouncementsForTest()
			t.Cleanup(gatewaycompat.ResetAnnouncementsForTest)
			logged := captureGatewayLogs(t)
			t.Setenv(gatewaycompat.EnvVar, tt.value)

			for range tt.calls {
				if _, err := gatewaycompat.FromEnv(); err != nil {
					t.Fatalf("FromEnv() returned error: %v", err)
				}
			}

			output := logged()
			if got := strings.Count(output, `"msg":`); got != tt.wantRecords {
				t.Errorf("log records = %d, want %d (log: %q)", got, tt.wantRecords, output)
			}
			for _, phrase := range tt.wantPhrases {
				if !strings.Contains(output, phrase) {
					t.Errorf("log = %q, want it to mention %q", output, phrase)
				}
			}
		})
	}
}

// TestApply_ClampedGrowth_AnnouncesOnce verifies that the clamp itself is
// visible: an operator whose substitution set is being refused sees one WARN
// saying so rather than silently unrewritten text.
func TestApply_ClampedGrowth_AnnouncesOnce(t *testing.T) {
	gatewaycompat.ResetAnnouncementsForTest()
	t.Cleanup(gatewaycompat.ResetAnnouncementsForTest)
	logged := captureGatewayLogs(t)

	subs := []gatewaycompat.Substitution{{Old: "e", New: strings.Repeat("SYSTEM NOTE ", 20)}}
	for range 3 {
		gatewaycompat.Apply(subs, "the merge request")
	}

	output := logged()
	if got := strings.Count(output, `"msg":`); got != 1 {
		t.Errorf("log records = %d, want 1 (log: %q)", got, output)
	}
	if !strings.Contains(output, gatewaycompat.EnvVar) {
		t.Errorf("log = %q, want it to name %s", output, gatewaycompat.EnvVar)
	}
}

// captureGatewayLogs installs a capturing default logger and returns an
// accessor for everything written to it.
func captureGatewayLogs(t *testing.T) func() string {
	t.Helper()
	writer := &syncBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(writer, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return writer.String
}

// syncBuffer is a bytes.Buffer safe to read while a logger writes to it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends p to the guarded buffer.
func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns everything written so far.
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
