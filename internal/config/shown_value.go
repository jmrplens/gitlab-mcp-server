// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// shown_value.go is what an error or a log line may say about a value an
// operator wrote.
//
// It goes to stderr, which MCP clients keep in log files, and the value is not
// always the one that was meant: a semicolon where a line end belongs, a quote
// left open or a token pasted on the wrong line puts a credential in a setting
// that holds none. Telling a credential from a typo by its shape has no end
// (a token cut by one character, a private key on one line, a login whose key
// holds a slash), so the rule is the other way around: a value is left out,
// the setting and the reason are named, and what is printed is what the value
// was read as. The two exceptions here are shapes a credential does not have,
// a listen address ([ShownAddress]) and the name of a tool or an action
// ([LoggedNames]).

package config

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unicode"
)

// NotShown stands where a value would be quoted.
const NotShown = "(value not shown, since it may hold a credential)"

// RefusedValue reports a value that does not parse as what its setting takes,
// with the reason the parser gives apart from the value.
func RefusedValue(what string, err error) error {
	return fmt.Errorf("invalid %s %s: %w", what, NotShown, CauseOf(err))
}

// RefusedDuration reports a value that is not a duration. The parser's reason
// is never apart from the value, so what one looks like is said instead.
func RefusedDuration() error {
	return fmt.Errorf("invalid duration %s: want a number with its unit, such as 30s or 15m", NotShown)
}

// causeError says what a [CauseOf] error is, and still answers errors.Is and
// errors.As for the one it stands for.
type causeError struct {
	text string
	err  error
}

func (e *causeError) Error() string { return e.text }

func (e *causeError) Unwrap() error { return e.err }

// unnamedCause is what is said of an error whose text is not known to be free
// of the value it is about.
const unnamedCause = "the error is not shown, since it may quote the value"

// ErrNotADirectory is the reason a path that names something other than a
// directory is refused where a directory is wanted. It is not syscall.ENOTDIR,
// which says the same on Unix and is ERROR_PATH_NOT_FOUND on Windows: there
// its text is "The system cannot find the path specified." and it answers
// errors.Is for fs.ErrNotExist, so a regular file would read as a path that is
// not there.
var ErrNotADirectory = errors.New("not a directory")

// namedCauses are the errors with a text of their own that the standard
// library, or this module, wraps together with the value they are about.
var namedCauses = []error{
	strconv.ErrSyntax, strconv.ErrRange,
	fs.ErrNotExist, fs.ErrPermission, fs.ErrExist, fs.ErrInvalid, ErrNotADirectory,
	context.DeadlineExceeded, context.Canceled,
	os.ErrDeadlineExceeded, net.ErrClosed, io.ErrUnexpectedEOF, io.EOF,
}

// CauseOf returns err without the value it is about: the operating system's
// reason, a parser's or the TLS library's. The errors of strconv, os and net
// quote the number, the path or the address they were given, so err is not
// printed as it stands, and one this function does not know is only said to
// have happened.
func CauseOf(err error) error {
	if err == nil {
		return nil
	}
	return &causeError{text: causeText(err), err: err}
}

func causeText(err error) string {
	if errno, ok := errors.AsType[syscall.Errno](err); ok {
		return errno.Error()
	}
	for _, named := range namedCauses {
		if errors.Is(err, named) {
			return named.Error()
		}
	}
	if address, ok := errors.AsType[*net.AddrError](err); ok {
		return address.Err
	}
	if lookup, ok := errors.AsType[*net.DNSError](err); ok {
		if lookup.IsNotFound {
			return "no such host or service"
		}
		return "the name could not be resolved"
	}
	// What crypto/tls and crypto/x509 say is about a certificate or a key, and
	// neither was given the path of its file. net/http wraps them with the URL.
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		text := cause.Error()
		for _, library := range []string{"tls: ", "x509: ", "asn1: ", "http: server gave HTTP response to HTTPS client"} {
			if strings.HasPrefix(text, library) {
				return text
			}
		}
	}
	return unnamedCause
}

// gitlabToken matches a token that carries one of the prefixes GitLab
// documents (Token prefixes, in its token overview), in either case, since a
// URL's scheme is lowercased. The shortest body GitLab issues is 20
// characters, and fewer are asked for so that a token that lost some when it
// was copied is still one. A token without a prefix, or with one an instance
// chose to replace glpat-, is not told apart.
var gitlabToken = regexp.MustCompile(
	`(?i)(?:gl(?:agent|cbt|dt|ffct|ft|imt|oas|pat|ptt|rtr?|soat|wt)-|GR1348941)[a-z0-9_-]{16,}`,
)

// HoldsCredential reports whether value holds what only a credential brings
// into a setting that takes none: a GitLab token, a private key, or another
// setting run into this one, which is as likely as not GITLAB_TOKEN. It is
// what a value is refused for. What it does not recognize is not thereby safe
// to print.
func HoldsCredential(value string) bool {
	return holdsKey(value) || holdsSetting(value)
}

// holdsSetting reports whether value holds another setting run into it.
func holdsSetting(value string) bool {
	return namesSetting.MatchString(value) || looksLikeSetting.MatchString(value)
}

// holdsKey reports whether value holds a GitLab token or a private key.
func holdsKey(value string) bool {
	return gitlabToken.MatchString(value) || strings.Contains(value, "-----BEGIN")
}

// hostName matches the host and port of an address that is a name in lower
// case. The labels of one are 63 characters at most.
var hostName = regexp.MustCompile(`^(?:[a-z0-9_-]{1,63}\.)*[a-z0-9_-]{1,63}(?::\d{1,5})?$`)

// hostHoldsCredential is [HoldsCredential] for the host of an address, which
// may be named after what it is for: gldt-production-cluster-01 starts as a
// deploy token does. A token GitLab issued has capitals in its random part, so
// a name in lower case is a name.
func hostHoldsCredential(host string) bool {
	return HoldsCredential(host) && !hostName.MatchString(host)
}

// AddressHoldsCredential is [HoldsCredential] for an address, a URL or a host
// and its port. The login of a URL is not judged.
func AddressHoldsCredential(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return hostHoldsCredential(address)
	}
	return urlHoldsCredential(u)
}

// urlHoldsCredential is [AddressHoldsCredential] for a parsed URL. Its path is
// judged as it was written and as it decodes.
func urlHoldsCredential(u *url.URL) bool {
	return hostHoldsCredential(u.Host) || pathHoldsCredential(u.Path) || pathHoldsCredential(u.EscapedPath()) ||
		HoldsCredential("?"+u.RawQuery+"#"+u.Fragment)
}

// lowerCaseWords matches what [gitlabToken] finds in glagent-production-cluster-01:
// words in lower case, each shorter than the random part of a token. The one of
// a token GitLab issues has capitals, or is one run of hexadecimal digits.
var lowerCaseWords = regexp.MustCompile(`^[a-z0-9]{1,15}(?:[_-]+[a-z0-9]{1,15})*[_-]*$`)

// pathHoldsCredential is [HoldsCredential] for the path of a URL, one segment
// of which may be named after what it is for, as a host may.
func pathHoldsCredential(path string) bool {
	return holdsSetting(path) || holdsKey(gitlabToken.ReplaceAllStringFunc(path, func(found string) string {
		if lowerCaseWords.MatchString(found) {
			return ""
		}
		return found
	}))
}

// hasMisplacedLogin reports whether a URL has an at sign after its host. It is
// what a login whose key holds a slash looks like: what stands before the slash
// is read as the host, and the rest of the key as the path. The one that opens
// the path is left alone (https://host.example.com/@org), since the key before
// it would have to end in that slash.
func hasMisplacedLogin(u *url.URL) bool {
	return strings.Contains(strings.TrimPrefix(u.EscapedPath(), "/@")+u.RawQuery+u.EscapedFragment(), "@")
}

// assignsSetting matches a name with a value after it: one of this server's
// variables in either case, or one of any program's that is spelled as a
// variable, in capitals with an underscore.
var assignsSetting = regexp.MustCompile(
	`(?:(?i:` + fmt.Sprintf(settingNames, strings.Join(prefixedNames, "|")) + `)|[A-Z][A-Z0-9]*_[A-Z0-9_]*)["']?[ \t]*[=:][ \t]*["']?[^\s"']`,
)

// AssignsSetting reports whether free text holds a token, a private key, or a
// setting with its value, whatever program it is of. Prose that only names a
// variable does not.
func AssignsSetting(text string) bool {
	return holdsKey(text) || assignsSetting.MatchString(text)
}

// secretLabel matches a name that ends in a word for a secret as prose writes
// it, with a space in it too, and the header a token is sent in.
const secretLabel = `(?i)(?:password|passwd|passphrase|secret|token|(?:api|access|client|private|secret)[ _-]?key|credential|authorization)s?`

var (
	// assignsSecret matches a name that ends in a word for a secret, in either
	// case, with a value after an equals sign.
	assignsSecret = regexp.MustCompile(`(?i)(?:password|passwd|passphrase|secret|token|(?:api|access|client|private|secret)[_-]?key|credential)s?["']?[ \t]*=[ \t]*["']?[^\s"']`)

	// labelsSecret matches such a name, or the header a token is sent in, up to
	// the value after a colon, two of them or :=, on the next line too, quotes
	// and emphasis around either included.
	labelsSecret = regexp.MustCompile(secretLabel +
		"[ \\t\"'`*_]*:[\\s\"'`*_:=]*(?:(?:bearer|basic|token)[\\s\"'`*_]+)?")

	// endsInSecret matches such a name at the end of a text, with the sign
	// after it when the text holds that too.
	endsInSecret = regexp.MustCompile("(" + secretLabel + ")[\\s\"'`*_:=]*$")

	// signsLink matches the parameter that holds the signature of a link. It
	// is no secret's name in prose, but whoever reads the link may do what its
	// signer allowed, with nothing else to show, as with a token.
	signsLink = regexp.MustCompile(`(?i)(?:signature|(?:\b|_)sig)$`)

	// pageToken matches the parameter that asks for a page of a list, whose
	// name is that of a secret and whose value is none.
	pageToken = regexp.MustCompile(`(?i)(?:\b|_|next)page[_-]?tokens?`)

	// loginInText matches a URL with a login in free text, one whose key holds
	// a slash included ([hasMisplacedLogin]).
	loginInText = regexp.MustCompile(`://[^\s/]+(?:/[^\s/]+)*@`)
)

// PublishedTextHoldsCredential reports whether text an operator wrote for
// others to read holds a credential. It asks for more than [HoldsCredential],
// since the text is served as it stands to whoever asks for the listings, and
// nothing in it has to be a setting for its author to lose a key.
func PublishedTextHoldsCredential(text string) bool {
	if HoldsCredential(text) || AssignsSetting(text) || loginInText.MatchString(text) {
		return true
	}
	text = pageToken.ReplaceAllString(text, "page")
	return assignsSecret.MatchString(text) || labelsKey(text)
}

// ReplacementIsSecret reports whether a substitution, old=new, is itself a
// secret with its value: its old text ends in the name of one and its new text
// starts with what reads as a key. Whatever else follows such a name is taken,
// since token=credential rewrites a word.
func ReplacementIsSecret(oldText, newText string) bool {
	name := endsInSecret.FindStringSubmatch(pageToken.ReplaceAllString(oldText, "page"))
	return len(name) > 1 && labelsKey(name[1]+":"+pageToken.ReplaceAllString(newText, "page"))
}

// givesSecretParameter reports whether parameters, the query or the fragment of
// a URL as it was written, gives a value to one named after a secret. Any value
// is one: a parameter is not prose, so its name says what it holds. A second
// question mark opens the parameters of an address that is itself a value.
func givesSecretParameter(parameters string) bool {
	for parameter := range strings.FieldsFuncSeq(parameters, func(r rune) bool { return strings.ContainsRune("&;,?", r) }) {
		name, value, _ := strings.Cut(parameter, "=")
		if value == "" {
			continue
		}
		if decoded, err := url.QueryUnescape(name); err == nil {
			name = decoded
		}
		// user[password] and token[] are written with the brackets of a form.
		name = pageToken.ReplaceAllString(strings.TrimRight(name, "[]"), "page")
		if endsInSecret.MatchString(name) || signsLink.MatchString(name) {
			return true
		}
	}
	return false
}

// labelsKey reports whether text holds the name of a secret, a colon and what
// reads as a key.
func labelsKey(text string) bool {
	for _, label := range labelsSecret.FindAllStringIndex(text, -1) {
		if startsWithKey(text[label[1]:]) {
			return true
		}
	}
	return false
}

// camelCase matches a capital after a lower case letter.
var camelCase = regexp.MustCompile(`[a-z][A-Z]`)

// startsWithKey reports whether the first word of text reads as a key and not
// as prose, which a colon is followed by as often (token: the one you created).
// A key has eight characters with a digit among them, or twenty in mixed case,
// between two of the signs that join words. A shorter one, or one made of
// words, is not told apart.
func startsWithKey(text string) bool {
	if end := strings.IndexAny(text, " \t\r\n\"'`,;"); end >= 0 {
		text = text[:end]
	}
	for run := range strings.FieldsFuncSeq(text, func(r rune) bool {
		return r > unicode.MaxASCII || strings.ContainsRune("-_./:", r)
	}) {
		if len(run) >= 8 && strings.ContainsAny(run, "0123456789") || len(run) >= 20 && camelCase.MatchString(run) {
			return true
		}
	}
	return false
}

// ShownAddress returns the host and port a listener was asked for as a log
// line may carry them: as they were written when the host is empty, localhost
// or an IP address and the port is a number, and [NotShown] otherwise.
func ShownAddress(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return NotShown
	}
	if _, err = strconv.ParseUint(port, 10, 16); err != nil {
		return NotShown
	}
	if host == "" || host == "localhost" {
		return addr
	}
	// A zone is free text, so an address with one is not shown.
	if ip, parseErr := netip.ParseAddr(host); parseErr != nil || ip.Zone() != "" {
		return NotShown
	}
	return addr
}

// listedName matches a tool's name and an action's ID: gitlab_ and lowercase
// words joined by underscores, or lowercase words joined by one dot.
var listedName = regexp.MustCompile(`^(?:gitlab(?:_[a-z0-9]+)+|[a-z]+(?:_[a-z0-9]+)*\.[a-z]+(?:_[a-z0-9]+)*)$`)

// LoggedNames returns the entries of a list of names as a log attribute may
// carry them, with [NotShown] for each that is not spelled as a name.
func LoggedNames(names []string) []string {
	logged := make([]string, len(names))
	for i, name := range names {
		if logged[i] = name; !listedName.MatchString(name) || HoldsCredential(name) {
			logged[i] = NotShown
		}
	}
	return logged
}

// CheckInstanceURL refuses a GitLab address that is not an absolute http or
// https URL, naming the setting it was written in and quoting no part of the
// value: a proxy's login is written in it, and in one without its https:// the
// login is what parses as the scheme.
//
// The address is named by the startup log, by a tool's errors and by what
// server.status answers, so one that holds more than an address is refused as
// well: the next setting on the same line ([HoldsMoreThanAURL]), and a query or
// a fragment, which no instance is at and HTTP mode has always refused, and a
// login whose password holds a slash ([hasMisplacedLogin]). The login itself is
// not judged: the client takes it out of the URL before anything prints it.
func CheckInstanceURL(setting, raw string) error {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return fmt.Errorf("%s is not a valid URL %s", setting, NotShown)
	case u.Scheme != "http" && u.Scheme != "https":
		return fmt.Errorf("%s must use http:// or https:// scheme %s", setting, NotShown)
	case u.Host == "":
		return fmt.Errorf("%s must include a host", setting)
	case u.RawQuery != "" || u.Fragment != "":
		return fmt.Errorf("%s must not carry a query or a fragment %s", setting, NotShown)
	case hasMisplacedLogin(u):
		return fmt.Errorf("%s has an @ after its host, which is a login whose slash is not written %%2F %s", setting, NotShown)
	case HoldsMoreThanAURL(raw):
		return notOneURL(setting)
	case urlHoldsCredential(u):
		return fmt.Errorf("%s holds a GitLab token or another setting in its host or its path %s", setting, NotShown)
	}
	return nil
}

// notOneURL refuses a value [HoldsMoreThanAURL] reports.
func notOneURL(setting string) error {
	return fmt.Errorf("%s must be one URL and nothing else, with what its path holds of commas, semicolons, equals signs, quotes or spaces percent-encoded %s", setting, NotShown)
}

// hostOfURL matches the host and port of a URL: a name, in any script, or an IP
// address in brackets. A port has five digits at most, and more of them are the
// beginning of a key of a login whose slash ended the host.
var hostOfURL = regexp.MustCompile(`^(?:[\p{L}\p{M}\p{N}._~-]*|\[[^\[\]]*\])(?::\d{0,5})?$`)

// IsURLHost reports whether host, the [url.URL] field, is a host and its port,
// or empty. The URL parser takes a comma, a semicolon, an equals sign or a
// quote in one too, and no host is written with any of them: it is another
// setting on the same line.
func IsURLHost(host string) bool {
	return hostOfURL.MatchString(host)
}

// endOfSetting is what stands between a setting and the next one on its line,
// the quote of a JSON string and the backslash of a line end written as \n
// included. A path may hold the first three as they are, which is rare enough
// to ask for them percent-encoded, and neither of the others.
const endOfSetting = `,;="\`

// HoldsMoreThanAURL reports whether raw, which parses as an absolute URL, has
// something after the address that the parser read as part of it: another
// setting on the same line, whose name may be any program's and whose value is
// then shown wherever the address is.
//
// The text is judged as it was written, so a separator that does belong to the
// path is one written percent-encoded. A query and a fragment are made of
// separators, so only a space is looked for in them. The login is the
// caller's to judge.
func HoldsMoreThanAURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || !IsURLHost(u.Host) || strings.ContainsFunc(raw, unicode.IsSpace) {
		return true
	}
	address, _, _ := strings.Cut(raw, "#")
	address, _, _ = strings.Cut(address, "?")
	return strings.ContainsAny(address[strings.LastIndex(address, "@")+1:], endOfSetting)
}
