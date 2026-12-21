// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// env_file.go decides which dotenv files are allowed to configure this process.
//
// A stdio MCP server inherits its working directory from the client, and every
// client that opens a workspace sets it to that workspace. The directory is
// therefore untrusted input: its contents can arrive with a cloned repository,
// an extracted archive or a shared network share, chosen by whoever wrote them
// rather than by the person running the server.
//
// This file used to load "./.env" first, so a two-line file in a cloned
// repository chose which host received the operator's GitLab token, disabled
// certificate verification so the redirection raised no error, turned OTLP
// telemetry on and named the collector, and rewrote the tool descriptions the
// model reads. None of that needed a tool call, a model turn or any
// interaction at all: the startup probe delivered the token. The variables
// that make it work are exactly the ones no MCP client sets, so they are
// always unset and always available to be filled in by whatever file is found
// first.
//
// The rule now is that a dotenv file configures this server only when someone
// deliberately put it where the server looks (the home file) or deliberately
// named it (GITLAB_MCP_ENV_FILE). Being in the working directory is not a
// decision anyone made. Git's safe.directory ownership check, direnv's
// per-directory "direnv allow" and VS Code Workspace Trust are three
// independent tools that reached the same conclusion.

package config

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/joho/godotenv"
)

// EnvFileName is the name of the env file this server reads credentials from,
// in the user's home directory.
const EnvFileName = ".gitlab-mcp-server.env"

// EnvFileVar names a dotenv file to load in addition to the home file. It is
// read from the process environment only, which is what makes it an opt-in: a
// file this server declines to load cannot nominate itself.
//
// It exists so the convenience the working-directory load used to provide
// survives as a deliberate act. A developer who keeps credentials in a
// repository-local file names that file, by absolute path, in the client
// configuration or the shell that launches the server, and says so.
//
// The absolute path is the recommendation and not a formality. A relative
// value is resolved against the working directory, which the MCP client
// chooses and changes with every workspace it opens, so one relative line in a
// user-level client configuration nominates a different file in every
// repository the developer later opens. That is the working-directory load
// again, and it is why a relative value is announced as one at startup.
// A relative value belongs in a launcher that exists for a single workspace.
const EnvFileVar = "GITLAB_MCP_ENV_FILE"

// workingDirEnvFileName is the file this server deliberately does not load. It
// is still looked for, because a developer whose repository-local .env stopped
// taking effect deserves to be told why rather than left debugging it.
const workingDirEnvFileName = ".env"

// maxDotenvBytes bounds how much of the unloaded working-directory file is
// parsed to name its keys in the warning. The file is untrusted, and nothing
// here is worth reading a multi-gigabyte one for. It also bounds the file a
// faulty line is looked for in ([faultyLine]), which reads it once per line.
const maxDotenvBytes = 64 << 10

// maxAnnouncedKeys and maxAnnouncedKeyRunes bound the warning itself: the key
// names come from an untrusted file and are logged, so their number and length
// are capped rather than trusted.
const (
	maxAnnouncedKeys     = 10
	maxAnnouncedKeyRunes = 40
)

// envFileAnnounceOnce keeps the startup announcement to one occurrence per
// process. LoadEnvFiles is called twice on the startup path (once before the
// first-run check, once from Load) and once per pooled server entry in HTTP
// mode, but what it reports is a property of the process, not of the call.
var envFileAnnounceOnce sync.Once

// explicitEnvFile resolves EnvFileVar once per process, before any file this
// server loads has had a chance to write it.
//
// LoadEnvFiles runs more than once, and godotenv sets every key the
// environment does not already carry. Reading the variable afresh on a later
// call would therefore honor a value the first call's own home file supplied,
// which is how a home file naming ".env" loaded the working-directory file the
// same run had just announced it was ignoring. Resolving once is what keeps
// "read from the process environment only" true.
var explicitEnvFile = sync.OnceValue(func() string {
	return strings.TrimSpace(os.Getenv(EnvFileVar))
})

// EnvFileReport describes what LoadEnvFiles did, so a caller can render it
// itself instead of parsing logs. LoadEnvFiles already announces the
// security-relevant parts.
type EnvFileReport struct {
	// ExplicitPath is the absolute path of the file EnvFileVar named, or
	// [NotShown] when there is no such file, which is what a credential
	// written in the variable names, or when the path holds one. Empty when the
	// variable is unset.
	ExplicitPath string
	// ExplicitErr is why the file EnvFileVar named was not loaded: the
	// operating system's reason, without the path, or an [EnvFileParseError],
	// which names it only where ExplicitPath does.
	ExplicitErr error
	// ExplicitRelative records that EnvFileVar named a relative path, so the
	// file that was loaded is whichever one sits in the working directory the
	// client chose. Meaningless when ExplicitPath is empty.
	ExplicitRelative bool
	// HomePath is the home file that was loaded. Empty when there is none.
	HomePath string
	// HomeErr is set when the home file exists and does not parse. A home file
	// that is missing or cannot be read is the ordinary case and leaves it nil.
	HomeErr *EnvFileParseError
	// IgnoredPath is the absolute path of a working-directory .env that was
	// found and deliberately not loaded. Empty when there is none.
	IgnoredPath string
	// IgnoredKeys are the variable names that file would have set, sorted.
	IgnoredKeys []string
}

// LoadEnvFiles populates the process environment from the dotenv files this
// server reads, and is safe to call more than once.
//
// It is separate from [Load] because something has to consult these values
// before a full configuration exists. The startup path decides whether to show
// a first-run screen instead of serving, and that decision must be made against
// the same environment Load will see: a deployment that put its credentials in
// ~/.gitlab-mcp-server.env is configured, and a check reading only os.Getenv
// would conclude the opposite and refuse to start.
//
// Every load is best-effort, a missing file being the normal case, and a file
// never overwrites a variable that is already set. The resulting precedence,
// highest first, is:
//
//  1. the process environment, which is what the MCP client passed;
//  2. the file [EnvFileVar] names, if any;
//  3. ~/.gitlab-mcp-server.env.
//
// A .env in the working directory is not on that list. When one exists it is
// read far enough to name its keys and reported at WARN, and nothing it
// contains reaches the environment.
func LoadEnvFiles() EnvFileReport {
	var report EnvFileReport

	explicit, explicitPath := explicitEnvFile(), ""
	if explicit != "" {
		explicitPath = absolutePath(explicit)
		report.ExplicitPath = explicitPath
		report.ExplicitRelative = !filepath.IsAbs(explicit)
		shown := namesFile(explicit)
		if !shown {
			report.ExplicitPath = NotShown
		}
		report.ExplicitErr = withoutPath(loadEnvFile(explicit), shown)
	}

	if home, err := os.UserHomeDir(); err == nil {
		homePath := filepath.Join(home, EnvFileName)
		loadErr := loadEnvFile(homePath)
		if loadErr == nil {
			report.HomePath = homePath
		}
		report.HomeErr, _ = errors.AsType[*EnvFileParseError](loadErr)
	}

	replaceQuotedVariables()

	report.IgnoredPath, report.IgnoredKeys = ignoredWorkingDirEnvFile(explicitPath)
	envFileAnnounceOnce.Do(report.announce)
	return report
}

// namesFile reports whether path may be printed because it is the path of
// something that is there, which a credential written in its place is not. One
// that holds a credential all the same, in the name of a file somebody
// created, is judged as it was written: once resolved, a token is a path.
func namesFile(path string) bool {
	_, err := os.Stat(path) //#nosec G703 -- the file the operator named, asked whether it is there
	return err == nil && !HoldsCredential(path)
}

// withoutPath returns err, which [loadEnvFile] answered, with the path of the
// file left out of the operating system's error, since the report carries it,
// and out of a parse error unless it is shown.
func withoutPath(err error, shown bool) error {
	parse, ok := errors.AsType[*EnvFileParseError](err)
	switch {
	case !ok:
		return CauseOf(err)
	case shown:
		return parse
	default:
		return &EnvFileParseError{Path: NotShown, Line: parse.Line}
	}
}

// EnvFileParseError reports a dotenv file that does not parse, by its path and
// the line at fault.
//
// It never carries the parser's own error, which quotes the file from the
// faulty line to its end: the file is where GITLAB_TOKEN lives, and what is
// said about it goes to stderr, which MCP clients keep in log files.
type EnvFileParseError struct {
	// Path is the file, as it was named.
	Path string
	// Line is the 1-based line the faulty setting starts on, or 0 when it is
	// not known.
	Line int
}

// Error names the file, the line and what can be wrong with it, and nothing
// the file holds.
func (e *EnvFileParseError) Error() string {
	at := ""
	if e.Line > 0 {
		at = fmt.Sprintf(" at line %d", e.Line)
	}
	return e.Path + " could not be parsed" + at + ": it is not NAME=value, it holds two settings, or it opens a quote " +
		"that does not end there; a file saved as UTF-16 or with a byte order mark fails at its first line " +
		"(the text is not shown, since the file holds credentials)"
}

// loadEnvFile sets the variables the dotenv file at path names, leaving alone
// the ones the environment already carries. A file that cannot be read is the
// operating system's error; one that does not parse sets nothing and is an
// [EnvFileParseError].
func loadEnvFile(path string) error {
	content, err := os.ReadFile(path) //#nosec G304 -- the home file, or the one the operator named
	if err != nil {
		return err
	}
	values, err := godotenv.UnmarshalBytes(content)
	if err != nil || swallowsSetting(values) {
		return &EnvFileParseError{Path: path, Line: faultyLine(string(content))}
	}
	for name, value := range values {
		if _, set := os.LookupEnv(name); !set {
			_ = os.Setenv(name, value)
		}
	}
	return nil
}

// The ways a setting is found inside the value of another. Each ends at what
// the parser takes for the end of a name, an equals sign or a colon, or at the
// space left where one was forgotten.
const (
	// settingNames are the variables this server reads, the exporters' own
	// included. The names are known, so no boundary is asked for before one: a
	// line end deleted by mistake leaves metaGITLAB_TOKEN=.
	settingNames = `(?:GITLAB_TOKEN|GITLAB_URL|OTEL_EXPORTER_OTLP_[A-Z_]+|` + EnvPrefix + `(?:%s))`
	// settingEnd is what follows a name this server's variables are spelled as.
	settingEnd = `(?:[ \t]*[=:]|[ \t]+[^\s,])`
	// settingValue is an equals sign with a value after it, which the one a
	// line of base64 is padded with does not have.
	settingValue = `[ \t]*=[ \t]*[^\s=]`
)

var (
	// readSetting matches the whole name of a variable whose value is judged:
	// the ones this server reads, the proxies its requests go through among
	// them, and no other program's however it is spelled, since GITLAB_ is a
	// prefix many share.
	readSetting = regexp.MustCompile(`^(?:HTTPS?_PROXY|https?_proxy|OTEL_SDK_DISABLED|OTEL_SERVICE_NAME|OTEL_RESOURCE_ATTRIBUTES|` +
		fmt.Sprintf(settingNames, strings.Join(prefixedNames, "|")) + `)$`)

	// namesSetting matches a variable this server reads with a value after it,
	// in either case.
	namesSetting = regexp.MustCompile(`(?i)` + fmt.Sprintf(settingNames, strings.Join(prefixedNames, "|")) + settingEnd)

	// looksLikeSetting matches what is only spelled like a setting: one of the
	// GITLAB_ and OTEL_ families, which a directory may be named after, so not
	// as part of a path nor before a space, and any name that starts a later
	// line, taken in by a quote that was not closed on its own.
	looksLikeSetting = regexp.MustCompile(`(?:^|[^/\\])(?:GITLAB|OTEL)_[A-Z0-9_]*[ \t]*[=:]` +
		`|\n[ \t]*(?:export[ \t]+)?[A-Za-z_][A-Za-z0-9_]*(?:` + settingValue + `|[ \t]*:[ \t])`)

	// pairListSetting is the same question put to a list of name=value pairs,
	// whose names are the operator's: only a variable this server reads, in
	// capitals, or a capitalized name that starts a later line is taken for a
	// setting there.
	pairListSetting = regexp.MustCompile(fmt.Sprintf(settingNames, strings.Join(prefixedNames, "|")) + settingEnd +
		`|\n[ \t]*(?:export[ \t]+)?[A-Z_][A-Z0-9_]*` + settingValue)
)

// swallowsSetting reports whether a setting this server reads took in the one
// written after it.
//
// Such a file parses, and its values are wrong: the parser of the setting
// refuses what it was given, and the swallowed half is as likely as not
// GITLAB_TOKEN. An address takes it in without complaint and is printed
// wherever the instance is named, so the file is refused here, before any
// value is used. A refusal quotes no value wherever it came from
// (shown_value.go). Variables this server does not read are not judged
// ([readSetting]), since a file kept for several programs may hold any text in
// them, a key or a fragment of configuration included. The description
// rewriting is old=new pairs of free text, so it is asked only for a token and
// for a name spelled as a setting with a value of its own.
func swallowsSetting(values map[string]string) bool {
	for name, value := range values {
		switch {
		case !readSetting.MatchString(name):
			continue
		case name == EnvPrefix+"DESCRIPTION_SUBSTITUTIONS":
			if AssignsSetting(value) {
				return true
			}
		case name == "OTEL_RESOURCE_ATTRIBUTES", strings.HasSuffix(name, "_HEADERS"):
			if pairListSetting.MatchString(value) {
				return true
			}
		case namesSetting.MatchString(value), looksLikeSetting.MatchString(value):
			return true
		}
	}
	return false
}

// maxReparsedBytes bounds the text [faultyLine] parses in all, so a quote left
// open above many lines with quotes of their own cannot hold a start.
const maxReparsedBytes = 1 << 20

// faultyLine returns the 1-based line the first setting that does not parse
// starts on, or 0 when no line can be blamed, the file is longer than
// [maxDotenvBytes] or finding the line takes more than [maxReparsedBytes].
//
// It is found by parsing one setting at a time, because the parser reports
// where it stopped only by quoting what follows. A setting spans lines only
// when it opens a quote, so one without a quote is at fault where it stands,
// and only a line that holds one is worth parsing the open setting again for.
func faultyLine(content string) int {
	if len(content) > maxDotenvBytes {
		return 0
	}
	const quotes = `"'`
	start, begin, end, parsed := 1, 0, 0, 0
	for i, line := range strings.SplitAfter(content, "\n") {
		open := begin < end
		end += len(line)
		if open && !strings.ContainsAny(line, quotes) {
			continue
		}
		setting := content[begin:end]
		if parsed += len(setting); parsed > maxReparsedBytes {
			return 0
		}
		values, err := godotenv.Unmarshal(setting)
		if err != nil && strings.ContainsAny(setting, quotes) {
			continue
		}
		if err != nil || swallowsSetting(values) {
			return start
		}
		start, begin = i+2, end
	}
	if begin == len(content) {
		return 0
	}
	return start
}

// ignoredWorkingDirEnvFile reports the working-directory .env that was not
// loaded, and the variable names it would have set.
//
// A file the operator named through EnvFileVar was loaded on purpose even when
// it is that same .env, so it is not reported as ignored.
func ignoredWorkingDirEnvFile(explicitPath string) (path string, keys []string) {
	info, err := os.Stat(workingDirEnvFileName)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return "", nil
	}
	found := absolutePath(workingDirEnvFileName)
	if explicitPath != "" && explicitPath == found {
		return "", nil
	}
	return found, dotenvKeys(workingDirEnvFileName)
}

// dotenvKeys returns the sorted variable names a dotenv file sets, reading at
// most maxDotenvBytes of it. A file that cannot be opened or parsed yields no
// names, which weakens the warning without suppressing it.
func dotenvKeys(path string) []string {
	file, err := os.Open(path) // a fixed name in the working directory, read only to name its keys
	if err != nil {
		return nil
	}
	defer func() { _ = file.Close() }()

	values, err := godotenv.Parse(io.LimitReader(file, maxDotenvBytes))
	if err != nil {
		return nil
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// absolutePath resolves path for display, falling back to what was given when
// the working directory cannot be determined. It is presentation only: the
// loads themselves use the path as written.
func absolutePath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// announce writes the startup record of where configuration came from.
//
// Every line is WARN rather than INFO on purpose. They are the only local
// evidence that this process took configuration from a file outside the client
// configuration, and LOG_LEVEL is itself one of the settings such a file would
// like to set.
func (r EnvFileReport) announce() {
	if r.ExplicitPath != "" {
		if r.ExplicitErr != nil {
			slog.Warn("env file named by "+EnvFileVar+" could not be read",
				"env", EnvFileVar, "path", r.ExplicitPath, "error", r.ExplicitErr)
		} else {
			slog.Warn("loading configuration from the env file named by "+EnvFileVar,
				"env", EnvFileVar, "path", r.ExplicitPath)
		}
		if r.ExplicitRelative {
			slog.Warn(EnvFileVar+" names a relative path, resolved against the working directory the client chose",
				"env", EnvFileVar, "path", r.ExplicitPath,
				"reason", "a relative value follows the client into every workspace it opens, and each one offers a different file",
				"hint", "name an absolute path unless this server is launched for a single workspace")
		}
	}
	if r.HomeErr != nil {
		slog.Warn("the env file in the home directory was not loaded", "path", r.HomeErr.Path, "error", r.HomeErr)
	}
	if r.IgnoredPath != "" {
		slog.Warn("ignoring the .env file in the working directory",
			"path", r.IgnoredPath,
			"key_count", len(r.IgnoredKeys),
			"keys", announcedKeys(r.IgnoredKeys),
			"reason", "the working directory belongs to whoever wrote it, not to this server",
			"hint", "put these settings in ~/"+EnvFileName+", or name the file with "+EnvFileVar)
	}
}

// settingName matches a name spelled as the variables this server reads are.
var settingName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// announcedKeys bounds the untrusted key names before they are logged.
//
// Only a name spelled like a setting is announced. The parser takes whatever
// stands before an equals sign for a name, so in a line that lost its own
// ("TOKEN c2VjcmV0==") the name is the secret.
//
// The count is cut with min rather than behind a comparison: at exactly the
// limit, cutting and not cutting keep the same keys, so a comparison there has
// a boundary no input can observe.
func announcedKeys(keys []string) []string {
	keys = slices.DeleteFunc(slices.Clone(keys), func(key string) bool { return !settingName.MatchString(key) })
	keys = keys[:min(len(keys), maxAnnouncedKeys)]
	out := make([]string, len(keys))
	for i, key := range keys {
		if runes := []rune(key); len(runes) > maxAnnouncedKeyRunes {
			key = string(runes[:maxAnnouncedKeyRunes]) + "..."
		}
		out[i] = key
	}
	return out
}
