// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// shown_value_test.go holds what an error may say of a value an operator
// wrote: why it was refused, and never the value, which may be a credential
// that ended up in the wrong setting.
package config

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// shownValueToken is the credential these tests put where it does not belong.
// Its tail is searched for, so a message that cuts the front of it is caught.
const (
	shownValueToken = "glpat-FAKEfakeFAKE" + shownValueTail
	shownValueTail  = "fake0001"
	// shownValueRoutable is the format GitLab issues today, whose dots are
	// what an address and a file name hold too.
	shownValueRoutable = "glpat-FAKEfakeFAKEfake-FAKE" + shownValueTail + "FA.01.0z1abcdef"
)

// TestHoldsCredential_KnowsATokenFromAName verifies that every prefix GitLab
// documents is recognized, whatever follows the token, and that a host or a
// file named after GitLab is not taken for one, since a start is refused for it.
func TestHoldsCredential_KnowsATokenFromAName(t *testing.T) {
	t.Parallel()

	const body = "FAKEfakeFAKEfake0001"
	tests := []struct {
		name, value string
		want        bool
	}{
		{"a routable token in a host", "https://" + shownValueRoutable + "/x", true},
		{"a token a URL parser lowercased", strings.ToLower(shownValueToken), true},
		{"a token one character short", "glpat-" + body[1:], true},
		{"a token four characters short", "glpat-" + body[4:], true},
		{"a private key", "-----BEGIN PRIVATE KEY-----\\nMIIE", true},
		{"the end of a token", body, false},
		{"a runner registration token", "GR1348941" + body, true},
		{"another setting", "x;GITLAB_TIER=free", true},
		{"a host named after GitLab", "https://gl-production-environment-europe.example.com", false},
		{"a host that starts as a token does", "https://gitlab-production-environment-europe.example.com", false},
		{"a directory named after GitLab", "/srv/GITLAB_DATA/ca.pem", false},
	}
	for _, prefix := range []string{
		"glpat", "gloas", "gldt", "glrt", "glrtr", "glcbt", "glptt", "glft", "glimt", "glagent", "glwt", "glsoat", "glffct",
	} {
		tests = append(tests, struct {
			name, value string
			want        bool
		}{prefix, prefix + "-" + body, true})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := HoldsCredential(tt.value); got != tt.want {
				t.Errorf("HoldsCredential(%q) = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}

// TestCauseOf_KeepsTheReasonAndNotTheValue verifies that the reason an
// operating system's, a parser's, a resolver's or a TLS library's error gives
// is said without the value it quotes, and that an error of another kind is
// only said to have happened.
func TestCauseOf_KeepsTheReasonAndNotTheValue(t *testing.T) {
	t.Parallel()

	_, syntaxErr := strconv.Atoi(shownValueToken)
	_, rangeErr := strconv.Atoi(strings.Repeat("9", 30))
	_, pairErr := tls.X509KeyPair([]byte(shownValueToken), []byte(shownValueToken))
	_, _, splitErr := net.SplitHostPort(shownValueToken)

	tests := []struct {
		name string
		err  error
		want string
	}{
		{"a file that is not there", &fs.PathError{Op: "open", Path: shownValueToken, Err: syscall.ENOENT}, syscall.ENOENT.Error()},
		{"a standard error wrapped", fmt.Errorf("stat %s: %w", shownValueToken, fs.ErrPermission), fs.ErrPermission.Error()},
		{"a file where a directory is wanted", fmt.Errorf("%s: %w", shownValueToken, ErrNotADirectory), "not a directory"},
		{"not a number", syntaxErr, "invalid syntax"},
		{"a number too long", rangeErr, "value out of range"},
		{"an address with no port", splitErr, "missing port in address"},
		{"a name that resolves to nothing", &net.DNSError{Err: "no such host", Name: shownValueToken, IsNotFound: true}, "no such host or service"},
		{"a name server that failed", &net.DNSError{Err: "server misbehaving", Name: shownValueToken}, "the name could not be resolved"},
		{"a certificate that is none", pairErr, pairErr.Error()},
		{"a TLS failure under a URL", &url.Error{Op: "Get", URL: "https://" + shownValueToken, Err: errors.New("x509: certificate has expired")}, "x509: certificate has expired"},
		{"a request that took too long", &url.Error{Op: "Get", URL: "https://" + shownValueToken, Err: context.DeadlineExceeded}, "context deadline exceeded"},
		{"a library's word further in", fmt.Errorf("%s: tls: no", shownValueToken), unnamedCause},
		{"anything else", errors.New("cannot read " + shownValueToken), unnamedCause},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := CauseOf(tt.err)
			if got.Error() != tt.want {
				t.Errorf("CauseOf() = %q, want %q", got, tt.want)
			}
			if strings.Contains(got.Error(), shownValueTail) {
				t.Errorf("CauseOf() = %q, which holds the credential", got)
			}
			if !errors.Is(got, tt.err) {
				t.Error("the error is not wrapped, so a caller cannot ask what it was")
			}
		})
	}

	if got := CauseOf(nil); got != nil {
		t.Errorf("CauseOf(nil) = %v, want nil", got)
	}
}

// TestRefusedValue_SaysTheReasonAndNotTheValue verifies that a refusal names
// what was expected and why the value is not it, whatever the value is: a
// short one is as likely the end of a credential as a typo.
func TestRefusedValue_SaysTheReasonAndNotTheValue(t *testing.T) {
	t.Parallel()

	_, err := strconv.Atoi("tne")
	refused := RefusedValue("thing", err)
	if want := "invalid thing " + NotShown + ": invalid syntax"; refused.Error() != want {
		t.Errorf("RefusedValue() = %q, want %q", refused, want)
	}
	if !errors.Is(refused, strconv.ErrSyntax) {
		t.Error("the reason is not wrapped, so a caller cannot ask for it")
	}
	if got := RefusedDuration().Error(); !strings.Contains(got, "such as 30s") || !strings.Contains(got, NotShown) {
		t.Errorf("RefusedDuration() = %q, want it to say what a duration looks like", got)
	}
}

// TestShownAddress_ShowsOnlyAnAddressAndAPort verifies that a listen address is
// printed only in the shapes no credential has.
func TestShownAddress_ShowsOnlyAnAddressAndAPort(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, value string
		shown       bool
	}{
		{"every interface", ":8080", true},
		{"localhost", "localhost:8080", true},
		{"an IPv4 address", "127.0.0.1:6060", true},
		{"an IPv6 address", "[::1]:6060", true},
		{"a zone", "[fe80::1%" + shownValueTail + "]:80", false},
		{"a host name", shownValueTail + ":8080", false},
		{"a port that is a word", "127.0.0.1:" + shownValueTail, false},
		{"a port out of range", "127.0.0.1:70000", false},
		{"no port", "127.0.0.1", false},
		{"a token", shownValueToken, false},
		{"a login", "u:" + shownValueToken + "@127.0.0.1:80", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := NotShown
			if tt.shown {
				want = tt.value
			}
			if got := ShownAddress(tt.value); got != want {
				t.Errorf("ShownAddress() = %s, want %s", got, want)
			}
		})
	}
}

// TestLoggedNames_LeavesOutWhatIsNotSpelledAsAName verifies that an exclusion
// that names nothing is still named, whatever its length, and that one no name
// is spelled like is not.
func TestLoggedNames_LeavesOutWhatIsNotSpelledAsAName(t *testing.T) {
	t.Parallel()

	got := LoggedNames([]string{
		"gitlab_group_protected_environment_lst", "issue.lst", "Issues",
		"x;GITLAB_TOKEN=" + shownValueToken, shownValueToken, shownValueRoutable, "FAKEfakeFAKEfake0001", "fakefakefakefake0001",
		// A runner registration token in lower case is spelled as a word of a name.
		"gitlab_gr1348941" + "fakefakefakefake0001",
	})
	want := []string{
		"gitlab_group_protected_environment_lst", "issue.lst",
		NotShown, NotShown, NotShown, NotShown, NotShown, NotShown, NotShown,
	}
	if !slices.Equal(got, want) {
		t.Errorf("LoggedNames() = %q, want %q", got, want)
	}
}

// TestCheckInstanceURL_RefusesWithoutQuoting verifies what is refused as the
// address of an instance, and that no refusal quotes any of it: the parser's
// error does, and so does the scheme of a URL that lost its https://.
func TestCheckInstanceURL_RefusesWithoutQuoting(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, value, want string
	}{
		{"an instance", "https://gitlab.example.com:8443/gitlab", ""},
		{"an instance behind a proxy's login", "https://user:p=a;s,s@gitlab.example.com", ""},
		{"a URL that does not parse", "https://u:" + shownValueToken + "@gitlab.example.com: x", "is not a valid URL"},
		{"a login standing for the scheme", shownValueToken + ":x@gitlab.example.com", "must use http:// or https://"},
		{"no host", "https://", "must include a host"},
		{"a setting after a comma", "https://gitlab.example.com,GITLAB_TOKEN=" + shownValueToken, "must be one URL"},
		{"a setting after a semicolon", "https://gitlab.example.com;X", "must be one URL"},
		{"a setting in the path", "https://gitlab.example.com/GITLAB_TOKEN=" + shownValueToken, "must be one URL"},
		{"a token for the login", "https://oauth2:" + shownValueRoutable + "@gitlab.example.com", ""},
		{"a token for the host", "https://" + shownValueRoutable, "holds a GitLab token"},
		{"a token in the path", "https://gitlab.example.com/" + shownValueToken, "holds a GitLab token"},
		{"a token glued to the host", "https://gitlab.example.com" + shownValueToken, "holds a GitLab token"},
		{"a host that starts as a deploy token does", "https://gldt-production-cluster-01.example.com:8443", ""},
		{"a host that ends as a runner token starts", "https://eaglrt-production-cluster-01.example.com", ""},
		{"a path that opens with an at sign", "https://gitlab.example.com/@org/gitlab", ""},
		{"a login whose key starts with digits and holds a slash", "https://u:1234567/" + shownValueTail, "must be one URL"},
		{"a login whose key holds a slash", "https://u/" + shownValueTail + "@gitlab.example.com", "has an @ after its host"},
		{"a login whose key holds a slash, written %40", "https://u/" + shownValueTail + "%40gitlab.example.com", ""},
		{"a space after the slash", "https://gitlab.example.com/ x", "must be one URL"},
		{"a space of its path's own, percent-encoded", "https://gitlab.example.com/git%20lab", ""},
		{"a quote after the host", `https://gitlab.example.com"x`, "must be one URL"},
		{"a token in the path, percent-encoded", "https://gitlab.example.com/" + strings.Replace(shownValueToken, "glpat", "gl%70at", 1), "holds a GitLab token"},
		{"another program's variable after a semicolon", "https://gitlab.example.com/;PRIVATE_TOKEN:x", "must be one URL"},
		{"a comma after the slash", "https://gitlab.example.com/,x", "must be one URL"},
		{"a query", "https://gitlab.example.com/?private_token=" + shownValueToken, "must not carry a query"},
		{"a fragment", "https://gitlab.example.com/#" + shownValueToken, "must not carry a query"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := CheckInstanceURL("GITLAB_URL", tt.value)
			if tt.want == "" {
				if err != nil {
					t.Errorf("CheckInstanceURL() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.HasPrefix(err.Error(), "GITLAB_URL "+tt.want) {
				t.Fatalf("CheckInstanceURL() = %v, want it to say GITLAB_URL %s", err, tt.want)
			}
			if strings.Contains(strings.ToLower(err.Error()), shownValueTail) {
				t.Errorf("CheckInstanceURL() = %v, which holds the credential", err)
			}
		})
	}
}

// TestHoldsMoreThanAURL_JudgesWhatIsWritten verifies what is taken for another
// setting after an address, whatever the setting is called, and that an
// address whose own path, query, login or host only resembles one is not.
func TestHoldsMoreThanAURL_JudgesWhatIsWritten(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, value string
		want        bool
	}{
		{"a semicolon in the path", "https://a.example.com/x;PROXY_PASSWORD=k", true},
		{"a comma in the path", "https://a.example.com/x,k", true},
		{"an equals sign in the path", "https://a.example.com/xAPI_KEY=k", true},
		{"a quote in the path", `https://a.example.com/x"k`, true},
		{"a line end written as \\n", `https://a.example.com/x\nk`, true},
		{"a space in the path", "https://a.example.com/x k", true},
		{"a space in the query", "https://a.example.com/x?a=b k", true},
		{"a space in the fragment", "https://a.example.com/x#a k", true},
		{"a comma in the host", "https://a.example.com,k", true},
		{"a semicolon in the host", "https://a.example.com;k", true},
		{"an equals sign in the host", "https://a.example.com=k", true},
		{"another sign in the host", "https://a.example.com&k", true},
		{"a separator in the path after a login", "https://u:p@a.example.com/x;k", true},
		{"what does not parse", "https://a.example.com:k", true},

		{"a host", "https://a.example.com", false},
		{"a host, its port and a path", "https://a.example.com:8443/x/y-z_1.2~3", false},
		{"a service name", "http://git_lab:80", false},
		{"a host in another script", "https://bücher.example.com/x", false},
		{"an IPv6 address", "http://[::1]:8080/x", false},
		{"separators that are percent-encoded", "https://a.example.com/x%2Cy%3Bz%3D%20", false},
		{"separators of the query and the fragment", "https://a.example.com/x?a=b,c;d=e#f=g,h", false},
		{"a login that holds them", "https://u:p=a;s,s@a.example.com/x", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := HoldsMoreThanAURL(tt.value); got != tt.want {
				t.Errorf("HoldsMoreThanAURL(%q) = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}

// TestLoad_ValueHoldingAnotherSetting_IsRefusedWithoutBeingQuoted hands each
// setting stdio refuses a value that took in the token, the way a client's own
// configuration can, where no dotenv file is judged first.
func TestLoad_ValueHoldingAnotherSetting_IsRefusedWithoutBeingQuoted(t *testing.T) {
	for _, name := range []string{
		"GITLAB_URL", "GITLAB_MCP_TOOL_SURFACE", "GITLAB_MCP_CAPABILITY_SURFACE", "GITLAB_MCP_META_PARAM_SCHEMA",
		"GITLAB_MCP_TIER", "GITLAB_MCP_READ_ONLY", "GITLAB_MCP_UPLOAD_MAX_FILE_SIZE", "GITLAB_MCP_ACTION_TIMEOUT",
		"GITLAB_MCP_LANGUAGE",
	} {
		t.Run(name, func(t *testing.T) {
			clearEnvFileKeys(t)
			t.Setenv("GITLAB_URL", "https://gitlab.example.com")
			t.Setenv("GITLAB_TOKEN", "x")
			t.Setenv(name, "https://a.example.com;GITLAB_TOKEN="+shownValueToken)

			_, err := Load()
			if err == nil {
				t.Fatal("Load() = nil error, want a refusal")
			}
			if strings.Contains(strings.ToLower(err.Error()), shownValueTail) || !strings.Contains(err.Error(), NotShown) {
				t.Errorf("Load() error = %q, want the value left out and said to be", err)
			}
		})
	}
}

// TestPublishedURLs_ThatOnlyResembleACredential_AreTaken verifies that an
// address a deployment may well have is not refused for a likeness: an at sign
// that opens the path, and a host or a segment of the path named as a token
// starts.
func TestPublishedURLs_ThatOnlyResembleACredential_AreTaken(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"https://mcp.example.com/@org/mcp",
		"https://mcp.example.com/glagent-production-cluster-01/mcp",
		"https://gldt-production-cluster-01.example.com/mcp",
		"https://mcp.example.com:8443/gitlab_mcp?tenant=a;b",
	} {
		t.Run(raw, func(t *testing.T) {
			t.Parallel()
			if err := ValidatePublicURL(raw); err != nil {
				t.Errorf("ValidatePublicURL() = %v, want nil", err)
			}
			if err := ValidateMetadataURL("--resource-documentation", raw); err != nil {
				t.Errorf("ValidateMetadataURL() = %v, want nil", err)
			}
		})
	}
}

// TestAddressHoldsCredential_JudgesAURLAndABareAddress verifies the question
// put to a collector's address, with a scheme or without, whose login is
// somebody else's to judge.
func TestAddressHoldsCredential_JudgesAURLAndABareAddress(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, value string
		want        bool
	}{
		{"a URL", "https://otel.example.com:4318/v1", false},
		{"a URL with a token for its login", "https://u:" + shownValueToken + "@otel.example.com", false},
		{"a URL with a token in its path", "https://otel.example.com/" + shownValueToken, true},
		{"a URL with a token in its query", "https://otel.example.com/?key=" + shownValueToken, true},
		{"a URL with a token after its host", "https://otel.example.com" + shownValueToken, true},
		{"a URL whose host starts as a token does", "https://gldt-production-cluster-01.example.com", false},
		{"an address", "gldt-production-cluster-01.example.com:4317", false},
		{"a token and a port", shownValueToken + ":4317", true},
		{"an address with a setting after it", "otel.example.com:4317;GITLAB_TOKEN=x", true},
		{"nothing", "", false},

		{"a path named as a token starts", "https://otel.example.com/glagent-production-cluster-01/v1", false},
		{"a token beside a path named as one", "https://otel.example.com/glagent-production-cluster-01/" + shownValueToken, true},
		{"a token of hexadecimal digits in a path", "https://otel.example.com/gloas-" + strings.Repeat("0af1", 16), true},
		{"a job token in a path", "https://otel.example.com/glcbt-64_" + "FAKEfakeFAKEfake0001", true},
		{"a token with separators in a path", "https://otel.example.com/glpat-fake_fake-Fake_fake01", true},
		{"a token in lower case in a path", "https://otel.example.com/" + strings.ToLower(shownValueToken), true},
		{"a private key in a path", "https://otel.example.com/-----BEGIN", true},
		{"a setting in a path", "https://otel.example.com/x:GITLAB_TOKEN:x", true},
		{"a setting run into a path named as a token", "https://otel.example.com/glagent-production-cluster-01-gitlab_token:x", true},
		{"a setting behind an escaped slash, seen only as written", "https://otel.example.com/a%2FGITLAB_OTHER=x", true},
		{"a URL that does not parse", "https://otel.example.com:port/v1", false},
		{"a URL that does not parse, with a token", "https://otel.example.com:port/" + shownValueToken, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := AddressHoldsCredential(tt.value); got != tt.want {
				t.Errorf("AddressHoldsCredential(%q) = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}

// TestPublishedTextHoldsCredential_KnowsACredentialFromProse verifies what is
// refused in text that is served as it stands, and that what an operator would
// write there, a variable's name included, is not.
func TestPublishedTextHoldsCredential_KnowsACredentialFromProse(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, value      string
		assigns, publish bool
	}{
		{"a token", "use " + shownValueToken, true, true},
		{"a private key", "-----BEGIN PRIVATE KEY-----", true, true},
		{"one of this server's settings", "for example GITLAB_TOKEN=k", true, true},
		{"one in lower case", "for example gitlab_token: k", true, true},
		{"one quoted as JSON", `for example", "GITLAB_TOKEN": "k`, true, true},
		{"one of another program", "for example;PROXY_PASSWORD=k", true, true},
		{"one of another program, with a colon", "for example\nAPI_KEY: k", true, true},
		{"one of this server's without a separator", "for example GITLAB_TOKEN k", false, true},
		{"a name for a secret", "for example password=k", false, true},
		{"a name for a secret, joined", "for example;dbPassword = k", false, true},
		{"a login", "see https://u:k@host.example.com", false, true},
		{"a login whose key holds a slash", "see https://u/k@host.example.com", false, true},
		{"prose", "for example: a merge request, or a token", false, false},
		{"a name on its own", "the PROXY_PASSWORD variable", false, false},
		{"a name before a full stop", "set API_KEY.", false, false},
		{"a name with nothing after its sign", "API_KEY=", false, false},
		{"an equals sign in prose", "state=opened", false, false},
		{"an address", "see https://docs.example.com/a/b, or ask a@b.example.com", false, false},

		{"a name for a secret before a colon", "for example password: FAKEfakeFAKEfake0001", false, true},
		{"a short key before a colon", "for example db_password:fake0001", false, true},
		{"a key with no digit, in mixed case", "for example token: FAKEfakeFAKEfakeFAKEfake", false, true},
		{"a key cut by its own punctuation", "for example api key: a.b-FAKEfake01/x_y", false, true},
		{"a key in the marks of a text", "for example **password:** `FAKEfake0001`", false, true},
		{"a header", "for example Authorization: Bearer FAKEfakeFAKEfake0001", false, true},
		{"a header of GitLab's", "for example private-token: FAKEfakeFAKEfake0001", false, true},
		{"a key after a second name", "for example token: password: FAKEfake0001", false, true},
		{"a key after the sign of an assignment", "for example password := FAKEfake0001", false, true},
		{"a key after two colons", "for example password:: FAKEfake0001", false, true},
		{"a name between underscores", "for example _password_: FAKEfake0001", false, true},
		{"a name between two underscores", "for example __api key:__ FAKEfake0001", false, true},
		{"a scheme between underscores", "for example Authorization: _Bearer_ FAKEfake0001", false, true},
		{"prose after the sign of an assignment", "password := the one you chose", false, false},
		{"prose after two colons", "token:: the one you created", false, false},
		{"prose after a name between underscores", "_password_: the one you chose", false, false},
		{"a page's cursor between underscores", "_page_token_: FAKEfake0001", false, false},
		{"prose after a colon", "token: the one you created", false, false},
		{"prose that ends in a colon", "the access token:", false, false},
		{"a word with digits after a colon", "token: base64-encoded, or sha256", false, false},
		{"a short list after a colon", "token: api,read_api,write_repository", false, false},
		{"a long word after a colon", "credentials: characteristically short-lived", false, false},
		{"a header in prose", "Authorization: Bearer authentication", false, false},
		{"a comma after a colon, before what reads as a key", "token:, FAKEfake0001", false, false},
		{"the shortest key with no digit", "token: FAKEfakeFAKEfakeFAKE", false, true},
		{"a word one letter shorter, in mixed case", "token: FAKEfakeFAKEfakeFAK", false, false},
		{"a word of another alphabet's letters after a colon", "password: contraseña1", false, false},
		{"a word longer than a key after a colon", "token: supercalifragilisticexpialidocious", false, false},

		{"a secret key", "for example aws_secret_access_key=k", false, true},
		{"a private key's name", "for example private_key = k", false, true},
		{"a client key's name", "for example client-key=k", false, true},
		{"a passphrase", "for example passphrase=k", false, true},
		{"a secret key before a colon", "for example secret_key: FAKEfake0001", false, true},
		{"an access key before a colon", "for example Access Key: FAKEfake0001", false, true},
		{"a passphrase before a colon", "for example passphrase: FAKEfake0001", false, true},
		{"a key on the line after a colon", "for example password:\n  FAKEfake0001", false, true},
		{"a key on the line after a scheme", "for example Authorization: Bearer\n FAKEfake0001", false, true},
		{"a private key in prose", "private key: PEM-encoded, kept in /etc/ssl/key2026.pem", false, false},
		{"an access key in prose", "access key: AWS access key ID", false, false},
		{"a key that is no secret", "primary key: 12345678, and access_key_id=k", false, false},
		{"prose on the line after a colon", "the access token:\ncreated in your profile", false, false},

		{"a page's cursor", "page_token=FAKEfake0001", false, false},
		{"a next page's cursor", "next_page_token: FAKEfake0001, pageToken=k and nextPageToken=k", false, false},
		{"a secret beside a page's cursor", "page_token=k&private_token=k", false, true},
		{"a secret for a page's cursor", "page_token=" + shownValueToken, true, true},
		{"a name that only ends in page", "homepage_token=k", false, true},
		{"an access token's parameter", "access_token=k", false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := AssignsSetting(tt.value); got != tt.assigns {
				t.Errorf("AssignsSetting(%q) = %v, want %v", tt.value, got, tt.assigns)
			}
			if got := PublishedTextHoldsCredential(tt.value); got != tt.publish {
				t.Errorf("PublishedTextHoldsCredential(%q) = %v, want %v", tt.value, got, tt.publish)
			}
		})
	}
}

// TestReplacementIsSecret_TellsAKeyFromARewrite verifies that a substitution
// whose two halves are a secret's name and its value is known, and that a
// rewrite of the same words is not taken for one.
func TestReplacementIsSecret_TellsAKeyFromARewrite(t *testing.T) {
	t.Parallel()
	const key = "FAKEfakeFAKEfake0001"
	for _, tt := range []struct {
		name, oldText, newText string
		want                   bool
	}{
		{"a name", "token", key, true},
		{"a name at the end of a text", "for example db_Password", key, true},
		{"a name in two words", "API keys", key, true},
		{"spaces around the sign", "token ", " " + key, true},
		{"a quoted value", `"secret"`, `"` + key + `"`, true},
		{"a name with its sign", "password:", key, true},
		{"a header", "Authorization", "Bearer " + key, true},
		{"a key with words after it", "token", key + " and more", true},
		{"a name that only ends in page", "homepage_token", key, true},
		{"a name between underscores", "_password_", key, true},

		{"a name between underscores and a word", "_password_", "passphrase", false},
		{"another word", "token", "credential", false},
		{"another name with a colon", "token", "access token: the one you created", false},
		{"a short value", "token", "PAT1", false},
		{"nothing", "token", "", false},
		{"a name that is not at the end", "token is set", key, false},
		{"a text that names no secret", "GitLab", key, false},
		{"a key in the text replaced", "token: " + key + " is set", "a token is set", false},
		{"a page's cursor", "page_token", key, false},
		{"a page's cursor in the new text", "token", "page_token: " + key, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := ReplacementIsSecret(tt.oldText, tt.newText); got != tt.want {
				t.Errorf("ReplacementIsSecret(%q, %q) = %v, want %v", tt.oldText, tt.newText, got, tt.want)
			}
		})
	}
}

// TestPublishedURLs_CarryingACredential_AreRefusedWithoutBeingQuoted verifies
// that no URL the protected-resource metadata publishes may hold a credential:
// the document is answered to anybody, so one that started would hand it to
// every client, and the refusal leaves it out.
func TestPublishedURLs_CarryingACredential_AreRefusedWithoutBeingQuoted(t *testing.T) {
	t.Parallel()

	validators := []struct {
		name     string
		validate func(string) error
	}{
		{"public url", ValidatePublicURL},
		{"metadata url", func(raw string) error { return ValidateMetadataURL("--resource-policy-uri", raw) }},
	}
	values := []struct{ name, raw string }{
		{"a login over https", "https://u:" + shownValueToken + "@mcp.example.com"},
		{"a user name alone", "https://" + shownValueRoutable + "@mcp.example.com"},
		{"a login over http", "http://u:" + shownValueToken + "@mcp.example.com"},
		{"a login in a URL that does not parse", "https://u:" + shownValueToken + "@mcp.example.com: x"},
		{"a login whose key holds a slash", "https://u/" + shownValueTail + "@mcp.example.com"},
		{"a token for the host", "https://" + shownValueRoutable},
		{"a token and no URL", shownValueRoutable},
		{"a token in the query", "https://mcp.example.com/?private_token=" + shownValueToken},
		{"another setting in the path", "https://mcp.example.com/;GITLAB_TOKEN=" + shownValueToken},
		{"another program's setting in the path", "https://mcp.example.com/mcp;PROXY_PASSWORD=" + shownValueTail},
		{"another program's setting in the host", "https://mcp.example.com,API_KEY=" + shownValueTail},
		{"a key alone in the host", "https://mcp.example.com," + shownValueTail},
		{"another program's setting after a space in the query", "https://mcp.example.com/mcp?a=b PROXY_PASSWORD=" + shownValueTail},
	}

	for _, validator := range validators {
		for _, value := range values {
			t.Run(validator.name+"/"+value.name, func(t *testing.T) {
				t.Parallel()
				err := validator.validate(value.raw)
				if err == nil || strings.Contains(err.Error(), shownValueTail) || !strings.Contains(err.Error(), NotShown) {
					t.Errorf("got %v, want a refusal that leaves the value out", err)
				}
			})
		}
	}
}

// TestPublishedURLs_NamingASecretInAParameter_AreRefusedWhateverItsValue
// verifies that a parameter named after a secret is enough to refuse a URL
// that is served to anybody, in its query and in its fragment, and that the
// refusal says which setting it is and leaves the value out. The values are of
// no format a token has.
func TestPublishedURLs_NamingASecretInAParameter_AreRefusedWhateverItsValue(t *testing.T) {
	t.Parallel()

	const value = "xyzzy"
	for _, tt := range []struct{ name, parameters string }{
		{"a token", "private_token=" + value},
		{"one character", "password=" + value[:1]},
		{"the key of an API", "apikey=" + value},
		{"a name of two words", "api%20key=" + value},
		{"the header a token is sent in", "Authorization=Bearer+" + value},
		{"capitals", "PRIVATE-TOKEN=" + value},
		{"a later parameter", "version=2&lang=en&client_secret=" + value},
		{"a parameter after a semicolon", "a=b;API_KEY=" + value},
		{"a parameter after a comma", "a=b,DB_PASSWORD=" + value},
		{"a parameter after a second question mark", "a=b?access_token=" + value},
		{"a name percent-encoded", "private%5Ftok%65n=" + value},
		{"a nested name", "user[password]=" + value},
		{"the name of a list", "token%5B%5D=" + value},
		{"a value that starts with an equals sign", "token==" + value},
		{"a secret beside a page's cursor", "page_token=" + value + "&token=" + value},
		{"a name that only ends in page", "homepage_token=" + value},
		{"the signature of a link", "expires=1&signature=" + value},
		{"the signature of a link, cut short", "sp=r&sig=" + value},
		{"the signature of an AWS link", "X-Amz-Signature=" + value},
		{"the credential of an AWS link", "X-Amz-Credential=" + value},
	} {
		for _, published := range []struct {
			flag, raw string
			validate  func(string) error
		}{
			{"--public-url", "https://mcp.example.com/mcp?" + tt.parameters, ValidatePublicURL},
			{"--resource-tos-uri", "https://mcp.example.com/tos?" + tt.parameters, validateTermsURL},
			{"--resource-tos-uri", "https://mcp.example.com/tos?a=b#" + tt.parameters, validateTermsURL},
		} {
			t.Run(tt.name+"/"+published.raw, func(t *testing.T) {
				t.Parallel()
				err := published.validate(published.raw)
				if err == nil {
					t.Fatal("the URL was taken")
				}
				for _, says := range []string{published.flag, "named after a secret", NotShown} {
					if !strings.Contains(err.Error(), says) {
						t.Errorf("the refusal does not say %q: %v", says, err)
					}
				}
				if strings.Contains(err.Error(), value) {
					t.Errorf("the refusal quotes the value: %v", err)
				}
			})
		}
	}
}

// TestPublishedURLs_WithOrdinaryParameters_AreTaken verifies the other half: a
// query that gives no secret a value is published as it was written.
func TestPublishedURLs_WithOrdinaryParameters_AreTaken(t *testing.T) {
	t.Parallel()
	for _, parameters := range []string{
		"version=2&lang=en&page=3&ref=main&id=7",
		"page_token=eyJpZCI6IjEwIn0",
		"nextPageToken=eyJpZCI6IjEwIn0&page%5Ftoken=eyJpZCI6IjEwIn0",
		"private_token=",
		"private_token=&lang=en",
		"token",
		"token&lang=en",
		"tokens_used=4&token_type=bearer&secretary=ann&password_hint=on",
		"topic=token&about=password",
		"key=7&access_key_id=7",
		"signature_version=4&config=x&designs=2",
		// design ends in sign, which is no signature of a link.
		"design=2",
		"a&&b=;,c",
	} {
		t.Run(parameters, func(t *testing.T) {
			t.Parallel()
			if err := ValidatePublicURL("https://mcp.example.com/mcp?" + parameters); err != nil {
				t.Errorf("ValidatePublicURL() = %v, want it taken", err)
			}
			if err := validateTermsURL("https://mcp.example.com/tos?" + parameters); err != nil {
				t.Errorf("ValidateMetadataURL() = %v, want it taken", err)
			}
			if err := validateTermsURL("https://mcp.example.com/tos#" + parameters); err != nil {
				t.Errorf("ValidateMetadataURL() with a fragment = %v, want it taken", err)
			}
		})
	}
}

// TestGivesSecretParameter_NameThatDoesNotDecode_IsJudgedAsWritten covers what
// the URL parser takes in a query and refuses in a fragment: an escape that is
// none, which leaves the other parameters judged.
func TestGivesSecretParameter_NameThatDoesNotDecode_IsJudgedAsWritten(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		parameters string
		want       bool
	}{
		{"%zzpassword=x", true},
		{"a%zz=b&p%61ssword=x", true},
		{"a%zz=b", false},
	} {
		t.Run(tt.parameters, func(t *testing.T) {
			t.Parallel()
			if got := givesSecretParameter(tt.parameters); got != tt.want {
				t.Errorf("givesSecretParameter(%q) = %v, want %v", tt.parameters, got, tt.want)
			}
		})
	}
}

// validateTermsURL is [ValidateMetadataURL] for one of the three flags.
func validateTermsURL(raw string) error {
	return ValidateMetadataURL("--resource-tos-uri", raw)
}
