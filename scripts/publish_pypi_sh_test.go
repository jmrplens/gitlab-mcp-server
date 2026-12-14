// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build unix

// publish_pypi_sh_test.go tests scripts/publish-pypi.sh against a stand-in
// python3, curl, dirname and venv.
//
// Release.yml's pypi job published through pypa/gh-action-pypi-publish,
// whose generated container action runs an image pypa names by a registry
// tag, inside a job holding the id-token: write PyPI's trusted publishing
// exchanges (issue 1243). The job runs this script with --trusted-publishing
// instead, so the script is what holds the properties the action held, and
// these cases hold it to each of them:
//
//   - the tools are installed from .github/requirements/pypi-publish.txt in
//     --require-hashes mode, from wheels only, and twine check --strict runs
//     with them before anything is uploaded;
//   - the upload token is minted the way PyPI documents trusted publishing by
//     hand: the audience pypi.org publishes, the job's OIDC token for it, and
//     a POST of that token to pypi.org's mint-token endpoint;
//   - every wheel is uploaded with a PEP 740 publish attestation, signed
//     first, so a signing failure mints nothing;
//   - twine uploads with --skip-existing, so a re-run of the job lands on the
//     files PyPI already holds without failing;
//   - each credential reaches the one process that needs it: the minted token
//     twine alone, the job's token request credential the identity request
//     and the signer alone, and none of them is ever a command-line argument;
//     the names that carry them are dropped before the script's first child
//     starts;
//   - every request is made over https alone, within a time limit, and fails
//     on an HTTP error with the answer still written out;
//   - a rehearsal (--dry-run) installs and checks, and stops before the mint:
//     nothing is signed and nothing is uploaded;
//   - a refusal anywhere on the way to the upload stops the run with PyPI's
//     own reasons, before twine is started.
//
// They run a copy of the script in a scratch tree holding the requirements
// file and a wheelhouse, with stand-ins first on PATH. Each stand-in is this
// test binary: python3 creates the venv the script asks for, whose python
// stands in for pip, twine and pypi-attestations, and hands every other call
// (the script's JSON reads) to the real python3; curl answers the three
// requests as GitHub and PyPI do; dirname answers the script's lookup of its
// own directory, which is the first child the script starts; and
// release_packages stands in for cmd/release_packages. Every stand-in records
// its arguments, its environment and, for curl, what it read on its standard
// input, which is what the cases judge. The fake credentials are constants of
// this file rather than values handed to the stand-ins, so the environment
// each one records carries only what the script passed on.

package scripts

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// The release, distribution and URLs every case works with.
const (
	pypiVersion      = "9.8.7"
	pypiDist         = "jmrplens_gitlab_mcp_server"
	pypiAudienceURL  = "https://pypi.org/_/oidc/audience"
	pypiMintURL      = "https://pypi.org/_/oidc/mint-token"
	pypiUploadURL    = "https://upload.pypi.org/legacy/"
	pypiIdentity     = "https://token.actions.example/idtoken"
	pypiRequestURL   = pypiIdentity + "?api-version=2.0"
	pypiRequestToken = "request-credential-of-the-job"
	pypiMinted       = "pypi-minted-upload-token"
	pypiStored       = "pypi-stored-api-token"
)

// pypiTags are the platform tags of the six wheels.
var pypiTags = []string{
	"manylinux_2_17_x86_64.manylinux2014_x86_64",
	"manylinux_2_17_aarch64.manylinux2014_aarch64",
	"macosx_11_0_x86_64",
	"macosx_11_0_arm64",
	"win_amd64",
	"win_arm64",
}

// pypiOIDCToken has the shape of the JWT the job's OIDC token stands for, a
// header, a payload and a signature, each base64url without padding and
// joined by dots, which is what publish-pypi.sh holds the token it is handed
// to. It is built rather than written out, so the source carries no literal a
// secret scanner reads as a token.
var pypiOIDCToken = strings.Join([]string{
	base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`)),
	base64.RawURLEncoding.EncodeToString([]byte("oidc-for-pypi")),
	base64.RawURLEncoding.EncodeToString([]byte("signature")),
}, ".")

// pypiSecrets are every credential a run can carry.
var pypiSecrets = []string{pypiRequestToken, pypiOIDCToken, pypiMinted, pypiStored}

// pypiInherited are what the job's environment may carry that the script
// reads, cleared from every run so that a case passes on a runner whose own
// job sets one.
var pypiInherited = []string{
	"GITHUB_ACTIONS", "ACTIONS_ID_TOKEN_REQUEST_URL", "ACTIONS_ID_TOKEN_REQUEST_TOKEN", "PYPI_TOKEN",
	"TWINE_USERNAME", "TWINE_PASSWORD", "TWINE_REPOSITORY_URL",
}

// pypiCall is one call a stand-in recorded.
type pypiCall struct {
	Tool  string            `json:"tool"`
	Argv  []string          `json:"argv"`
	Env   map[string]string `json:"env"`
	Stdin string            `json:"stdin"`
}

func init() {
	standins["pypi-dirname"] = pypiDirname
	standins["pypi-release-packages"] = pypiReleasePackages
	standins["pypi-python3"] = pypiPython3
	standins["pypi-python"] = pypiPython
	standins["pypi-curl"] = pypiCurl
}

// pypiRecord appends one call to the record PYPI_CALLS names.
func pypiRecord(tool string, args []string, stdin string) {
	env := map[string]string{}
	for _, pair := range os.Environ() {
		name, value, _ := strings.Cut(pair, "=")
		env[name] = value
	}
	line, err := json.Marshal(pypiCall{Tool: tool, Argv: args, Env: env, Stdin: stdin})
	if err == nil {
		var log *os.File
		log, err = os.OpenFile(os.Getenv("PYPI_CALLS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // G703: PYPI_CALLS is the record below the t.TempDir of the test that started this stand-in
		if err == nil {
			_, err = log.Write(append(line, '\n'))
			err = closeAfter(log, err)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "stand-in %s: recording the call: %v\n", tool, err)
		os.Exit(99)
	}
}

// closeAfter closes f and returns the first of err and the close's error.
func closeAfter(f *os.File, err error) error {
	if closeErr := f.Close(); err == nil {
		return closeErr
	}
	return err
}

// pypiDirname is GNU dirname's answer for the one path the script hands it.
func pypiDirname(_ string, args []string) int {
	pypiRecord("dirname", args, "")
	name := strings.TrimRight(args[len(args)-1], "/")
	if name == "" {
		name = "/"
	}
	fmt.Println(path.Dir(name))
	return 0
}

// pypiReleasePackages is cmd/release_packages: pypi writes the six wheels,
// validate-pypi passes unless STANDIN_VALIDATE_EXIT says otherwise.
func pypiReleasePackages(_ string, args []string) int {
	pypiRecord("release_packages", args, "")
	after := func(flag string) string {
		if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
			return args[i+1]
		}
		return ""
	}
	switch args[0] {
	case "pypi":
		out := after("--out")
		if err := os.MkdirAll(out, 0o750); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		for _, tag := range pypiTags {
			name := filepath.Join(out, pypiDist+"-"+after("--version")+"-py3-none-"+tag+".whl")
			if err := os.WriteFile(name, []byte("a wheel"), 0o600); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
		return 0
	case "validate-pypi":
		return envStatus("STANDIN_VALIDATE_EXIT", 0)
	}
	fmt.Fprintln(os.Stderr, "stand-in release_packages: unexpected "+strings.Join(args, " "))
	return 1
}

// envStatus returns the exit status the variable name holds, or fallback.
func envStatus(name string, fallback int) int {
	if value := os.Getenv(name); value != "" {
		if status, err := strconv.Atoi(value); err == nil {
			return status
		}
	}
	return fallback
}

// pypiPython3 creates the venv the script asks for, its python one more
// stand-in, and hands every other call to the real python3 config names.
func pypiPython3(python3 string, args []string) int {
	pypiRecord("python3", args, "")
	if len(args) >= 3 && args[0] == "-m" && args[1] == "venv" {
		self, err := os.Executable()
		if err == nil {
			err = os.MkdirAll(filepath.Join(args[2], "bin"), 0o750) //nolint:gosec // G703: the venv the script under test asked for, below the test's TMPDIR
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(args[2], "bin", "python"), []byte(standinWrapper(self, "pypi-python", "")), 0o700) //nolint:gosec // G306: the venv's python must be executable, below the test's own t.TempDir
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	err := syscall.Exec(python3, append([]string{python3}, args...), os.Environ()) //nolint:gosec // G204: the real python3 the test resolved, run with the arguments the script under test passed
	fmt.Fprintf(os.Stderr, "stand-in python3: running %s: %v\n", python3, err)
	return 1
}

// pypiPython is the venv's python: pip, twine and pypi-attestations.
func pypiPython(_ string, args []string) int {
	pypiRecord("python", args, "")
	command := strings.Join(args[:min(3, len(args))], " ")
	switch command {
	case "-m pip install", "-m twine check", "-m twine upload":
		return 0
	case "-m pypi_attestations sign":
		if os.Getenv("STANDIN_SIGN_EXIT") != "" {
			return envStatus("STANDIN_SIGN_EXIT", 1)
		}
		if os.Getenv("STANDIN_SIGN_WRITES") == "nothing" {
			return 0
		}
		for _, wheel := range args[3:] {
			if err := os.WriteFile(wheel+".publish.attestation", []byte("{}"), 0o600); err != nil { //nolint:gosec // G703: beside a wheel of the test's own wheelhouse
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
		return 0
	}
	fmt.Fprintln(os.Stderr, "stand-in python: unexpected "+strings.Join(args, " "))
	return 1
}

// pypiCurl answers the three requests as GitHub and PyPI do.
func pypiCurl(_ string, args []string) int {
	reads := slices.Contains(args, "@-")
	for i, arg := range args {
		if arg == "--config" && i+1 < len(args) && args[i+1] == "-" {
			reads = true
		}
	}
	stdin := ""
	if reads {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		stdin = string(data)
	}
	pypiRecord("curl", args, stdin)
	answer := func(body string, status int) int {
		fmt.Print(body)
		if status >= 400 && slices.Contains(args, "--fail-with-body") {
			return 22
		}
		return 0
	}
	orDefault := func(name, fallback string) string {
		if value, ok := os.LookupEnv(name); ok {
			return value
		}
		return fallback
	}
	url := ""
	for _, arg := range args {
		if strings.HasPrefix(arg, "https://") {
			url = arg
			break
		}
	}
	base, _, _ := strings.Cut(url, "?")
	switch {
	case url == pypiAudienceURL:
		return answer(orDefault("STANDIN_AUDIENCE_BODY", `{"audience": "pypi"}`), envStatus("STANDIN_AUDIENCE_STATUS", 200))
	case base == pypiIdentity:
		if !strings.Contains(stdin, `header = "Authorization: bearer `+pypiRequestToken+`"`) {
			return answer(`{"message": "Bad credentials"}`, 401)
		}
		return answer(orDefault("STANDIN_OIDC_BODY", `{"count": 1, "value": "`+pypiOIDCToken+`"}`), 200)
	case url == pypiMintURL:
		var body any
		if err := json.Unmarshal([]byte(stdin), &body); err != nil || !reflect.DeepEqual(body, map[string]any{"token": pypiOIDCToken}) {
			return answer(`{"message": "Token request failed", "errors": [{"code": "invalid-payload", "description": "the request carries no token"}]}`, 422)
		}
		return answer(orDefault("STANDIN_MINT_BODY", `{"success": true, "token": "`+pypiMinted+`"}`), envStatus("STANDIN_MINT_STATUS", 200))
	}
	fmt.Fprintln(os.Stderr, "curl: (6) Could not resolve host")
	return 6
}

// pypiTree is one scratch tree with a copy of the script.
type pypiTree struct {
	work, requirements, wheelhouse, callsLog string
	env                                      map[string]string
}

// newPypiTree lays out the tree and the stand-ins.
func newPypiTree(t *testing.T) *pypiTree {
	t.Helper()
	requireTool(t, "bash")
	python3 := requireTool(t, "python3")
	// The script makes the paths it is given absolute with cd and pwd, and
	// macOS's bash answers with /private/var for a directory below /var, so
	// the tree is named by its resolved path and one spelling holds for both.
	work, resolveErr := filepath.EvalSymlinks(t.TempDir())
	if resolveErr != nil {
		t.Fatalf("resolving the work directory: %v", resolveErr)
	}
	copyFile(t, rootPath(t, "scripts", "publish-pypi.sh"), filepath.Join(work, "scripts", "publish-pypi.sh"), 0o755)
	if err := os.MkdirAll(filepath.Join(work, "dist"), 0o750); err != nil {
		t.Fatalf("creating dist: %v", err)
	}
	tree := &pypiTree{
		work:         work,
		requirements: filepath.Join(work, ".github", "requirements", "pypi-publish.txt"),
		wheelhouse:   filepath.Join(work, "pypi", "dist"),
		callsLog:     filepath.Join(work, "calls.jsonl"),
	}
	copyFile(t, rootPath(t, ".github", "requirements", "pypi-publish.txt"), tree.requirements, 0o644)
	bin := filepath.Join(work, "bin")
	writeStandin(t, filepath.Join(bin, "python3"), "pypi-python3", python3)
	writeStandin(t, filepath.Join(bin, "curl"), "pypi-curl", "")
	writeStandin(t, filepath.Join(bin, "dirname"), "pypi-dirname", "")
	writeStandin(t, filepath.Join(bin, "release_packages"), "pypi-release-packages", "")
	temporary := filepath.Join(work, "tmp")
	if err := os.MkdirAll(temporary, 0o750); err != nil {
		t.Fatalf("creating %s: %v", temporary, err)
	}
	tree.env = map[string]string{
		"PATH":             bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"PYPI_CALLS":       tree.callsLog,
		"TMPDIR":           temporary,
		"RELEASE_PACKAGES": filepath.Join(bin, "release_packages"),
	}
	return tree
}

// writeWheels writes the six wheels of version and the extra files.
func (p *pypiTree) writeWheels(t *testing.T, version string, extra ...string) {
	t.Helper()
	var names []string
	for _, tag := range pypiTags {
		names = append(names, pypiDist+"-"+version+"-py3-none-"+tag+".whl")
	}
	for _, name := range append(names, extra...) {
		writeFile(t, filepath.Join(p.wheelhouse, name), "a wheel", 0o644)
	}
}

// wheels returns the paths of the six wheels of the release, sorted.
func (p *pypiTree) wheels() []string {
	var out []string
	for _, tag := range pypiTags {
		out = append(out, filepath.Join(p.wheelhouse, pypiDist+"-"+pypiVersion+"-py3-none-"+tag+".whl"))
	}
	slices.Sort(out)
	return out
}

// trusted is the environment of a job holding id-token: write, with extra
// over it.
func pypiTrusted(extra map[string]string) map[string]string {
	env := map[string]string{"ACTIONS_ID_TOKEN_REQUEST_URL": pypiRequestURL, "ACTIONS_ID_TOKEN_REQUEST_TOKEN": pypiRequestToken}
	maps.Copy(env, extra)
	return env
}

// run runs the copy of the script with args and env over the tree's own.
func (p *pypiTree) run(t *testing.T, env map[string]string, args ...string) result {
	t.Helper()
	set := maps.Clone(p.env)
	maps.Copy(set, env)
	argv := append([]string{"bash", filepath.Join(p.work, "scripts", "publish-pypi.sh"), "dist", pypiVersion}, args...)
	return run(t, invocation{
		argv:  argv,
		env:   environ(set, func(name string) bool { return slices.Contains(pypiInherited, name) }),
		dir:   p.work,
		stdin: strings.NewReader(""),
	})
}

// recorded returns every call a stand-in recorded, in the order the script
// made them.
func (p *pypiTree) recorded(t *testing.T) []pypiCall {
	t.Helper()
	var out []pypiCall
	for line := range strings.SplitSeq(strings.TrimSpace(readFile(t, p.callsLog)), "\n") {
		if line == "" {
			continue
		}
		var call pypiCall
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			t.Fatalf("reading a recorded call: %v", err)
		}
		out = append(out, call)
	}
	return out
}

// calls returns the recorded calls but the script's lookups of its own
// directory.
func (p *pypiTree) calls(t *testing.T) []pypiCall {
	t.Helper()
	return slices.DeleteFunc(p.recorded(t), func(c pypiCall) bool { return c.Tool == "dirname" })
}

// pypiURL returns the https URL a curl call names.
func pypiURL(call pypiCall) string {
	for _, arg := range call.Argv {
		if strings.HasPrefix(arg, "https://") {
			return arg
		}
	}
	return ""
}

// pypiLabel names one call: the tool, and what it was asked to do.
func pypiLabel(call pypiCall) string {
	argv := call.Argv
	switch call.Tool {
	case "curl":
		base, _, _ := strings.Cut(pypiURL(call), "?")
		return "curl " + base
	case "python":
		return strings.Join(argv[1:3], " ")
	case "dirname":
		return "dirname"
	case "release_packages":
		return "release_packages " + argv[0]
	}
	if len(argv) > 0 && argv[0] == "-c" {
		return "python3 -c"
	}
	if len(argv) > 1 && argv[0] == "-m" {
		return "python3 " + strings.Join(argv[:2], " ")
	}
	return "python3 " + filepath.Base(argv[0])
}

// nonJSONCalls returns the calls but the interpreter's own JSON reads.
func (p *pypiTree) nonJSONCalls(t *testing.T) []pypiCall {
	t.Helper()
	return slices.DeleteFunc(p.calls(t), func(c pypiCall) bool { return pypiLabel(c) == "python3 -c" })
}

// steps labels each call but the interpreter's own JSON reads.
func (p *pypiTree) steps(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, call := range p.nonJSONCalls(t) {
		out = append(out, pypiLabel(call))
	}
	return out
}

// call returns the one call labeled label.
func (p *pypiTree) call(t *testing.T, label string) pypiCall {
	t.Helper()
	var found []pypiCall
	for _, call := range p.nonJSONCalls(t) {
		if pypiLabel(call) == label {
			found = append(found, call)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%s ran %d times: %q", label, len(found), p.steps(t))
	}
	return found[0]
}

// holders labels every recorded call whose environment carries secret. The
// interpreter's JSON reads and the script's lookups of its own directory
// count too: a child of either kind inherits whatever the script still
// exports when it starts.
func (p *pypiTree) holders(t *testing.T, secret string) []string {
	t.Helper()
	var out []string
	for _, call := range p.recorded(t) {
		for name, value := range call.Env {
			if strings.Contains(name, secret) || strings.Contains(value, secret) {
				out = append(out, pypiLabel(call))
				break
			}
		}
	}
	return out
}

// readers returns the URLs of the curl calls that read secret on their
// standard input.
func (p *pypiTree) readers(t *testing.T, secret string) []string {
	t.Helper()
	var out []string
	for _, call := range p.calls(t) {
		if strings.Contains(call.Stdin, secret) {
			out = append(out, pypiURL(call))
		}
	}
	return out
}

// after returns the argument that follows flag in argv.
func after(t *testing.T, argv []string, flag string) string {
	t.Helper()
	i := slices.Index(argv, flag)
	if i < 0 || i+1 >= len(argv) {
		t.Fatalf("%q carries no %s", argv, flag)
	}
	return argv[i+1]
}

// hasPair reports whether argv carries first immediately followed by second.
func hasPair(argv []string, first, second string) bool {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == first && argv[i+1] == second {
			return true
		}
	}
	return false
}

// underWheelhouse returns the arguments of argv inside the wheelhouse,
// sorted.
func (p *pypiTree) underWheelhouse(argv []string) []string {
	var out []string
	for _, arg := range argv {
		if strings.HasPrefix(arg, p.wheelhouse) {
			out = append(out, arg)
		}
	}
	slices.Sort(out)
	return out
}

// TestPublishPypi_TrustedPublishing_AttestsEachWheelThenUploadsWithAMintedToken
// verifies the whole trusted publishing run, step by step.
func TestPublishPypi_TrustedPublishing_AttestsEachWheelThenUploadsWithAMintedToken(t *testing.T) {
	tree := newPypiTree(t)
	tree.writeWheels(t, pypiVersion)
	res := tree.run(t, pypiTrusted(nil), "--no-assemble", "--trusted-publishing")
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.output())
	}
	steps := []string{
		"python3 -m venv", "pip install", "twine check", "pypi_attestations sign",
		"curl " + pypiAudienceURL, "curl " + pypiIdentity, "curl " + pypiMintURL, "twine upload",
	}
	if got := tree.steps(t); !slices.Equal(got, steps) {
		t.Fatalf("steps = %q, want %q", got, steps)
	}

	install := tree.call(t, "pip install").Argv
	if !slices.Contains(install, "--require-hashes") || !hasPair(install, "--only-binary", ":all:") {
		t.Errorf("pip install is not hash-checked from wheels only: %q", install)
	}
	if got := after(t, install, "-r"); got != tree.requirements {
		t.Errorf("pip installs %s, want %s", got, tree.requirements)
	}
	if got, want := tree.call(t, "twine check").Argv[3:], append([]string{"--strict"}, tree.wheels()...); !slices.Equal(got, want) {
		t.Errorf("twine check %q, want %q", got, want)
	}
	if got := slices.Sorted(slices.Values(tree.call(t, "pypi_attestations sign").Argv[3:])); !slices.Equal(got, tree.wheels()) {
		t.Errorf("signed %q, want %q", got, tree.wheels())
	}
	if identity := tree.call(t, "curl "+pypiIdentity); !slices.Contains(identity.Argv, pypiRequestURL+"&audience=pypi") {
		t.Errorf("the identity request does not ask for the audience pypi.org publishes: %q", identity.Argv)
	}
	var mint any
	if err := json.Unmarshal([]byte(tree.call(t, "curl "+pypiMintURL).Stdin), &mint); err != nil || !reflect.DeepEqual(mint, map[string]any{"token": pypiOIDCToken}) {
		t.Errorf("the mint request body is %v (%v), want the job's token", mint, err)
	}

	upload := tree.call(t, "twine upload")
	argv := upload.Argv[3:]
	for _, flag := range []string{"--non-interactive", "--skip-existing", "--attestations"} {
		if !slices.Contains(argv, flag) {
			t.Errorf("twine upload carries no %s: %q", flag, argv)
		}
	}
	if got := after(t, argv, "--repository-url"); got != pypiUploadURL {
		t.Errorf("twine uploads to %s, want %s", got, pypiUploadURL)
	}
	files := slices.Clone(tree.wheels())
	for _, wheel := range tree.wheels() {
		files = append(files, wheel+".publish.attestation")
	}
	slices.Sort(files)
	if got := tree.underWheelhouse(argv); !slices.Equal(got, files) {
		t.Errorf("uploaded %q, want %q", got, files)
	}
	if upload.Env["TWINE_USERNAME"] != "__token__" || upload.Env["TWINE_PASSWORD"] != pypiMinted {
		t.Error("twine is not handed the minted token as __token__")
	}
	if !strings.Contains(res.stdout, "published version "+pypiVersion) {
		t.Errorf("stdout does not report the publish: %s", res.stdout)
	}
}

// TestPublishPypi_Credentials_ReachTheOneProcessThatNeedsEachAndNoCommandLine
// verifies where every credential travels.
func TestPublishPypi_Credentials_ReachTheOneProcessThatNeedsEachAndNoCommandLine(t *testing.T) {
	tree := newPypiTree(t)
	tree.writeWheels(t, pypiVersion)
	res := tree.run(t, pypiTrusted(nil), "--no-assemble", "--trusted-publishing")
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.output())
	}
	for _, call := range tree.recorded(t) {
		for _, secret := range pypiSecrets {
			if strings.Contains(strings.Join(call.Argv, " "), secret) {
				// A command line is readable by every process.
				t.Errorf("%s carries a credential on its command line", pypiLabel(call))
			}
		}
	}
	for secret, want := range map[string][]string{
		pypiMinted:       {"twine upload"},
		pypiRequestToken: {"pypi_attestations sign"},
		pypiOIDCToken:    nil,
	} {
		if got := tree.holders(t, secret); !slices.Equal(got, want) {
			t.Errorf("a credential is in the environment of %q, want %q", got, want)
		}
	}
	signer := tree.call(t, "pypi_attestations sign").Env
	if signer["ACTIONS_ID_TOKEN_REQUEST_URL"] != pypiRequestURL || signer["ACTIONS_ID_TOKEN_REQUEST_TOKEN"] != pypiRequestToken {
		t.Error("the signer is not handed the job's token request")
	}
	if got, want := tree.readers(t, pypiRequestToken), []string{pypiRequestURL + "&audience=pypi"}; !slices.Equal(got, want) {
		t.Errorf("the request credential is read by %q, want %q", got, want)
	}
	if got, want := tree.readers(t, pypiOIDCToken), []string{pypiMintURL}; !slices.Equal(got, want) {
		t.Errorf("the job's token is read by %q, want %q", got, want)
	}
}

// TestPublishPypi_CredentialNames_AreDroppedBeforeTheFirstChildStarts
// verifies that the script's first child inherits no name that carries a
// credential.
func TestPublishPypi_CredentialNames_AreDroppedBeforeTheFirstChildStarts(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		env  map[string]string
	}{
		{name: "trusted publishing", args: []string{"--no-assemble", "--trusted-publishing"}, env: pypiTrusted(nil)},
		{name: "a stored token", args: []string{"--no-assemble"}, env: map[string]string{"PYPI_TOKEN": pypiStored}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newPypiTree(t)
			tree.writeWheels(t, pypiVersion)
			res := tree.run(t, tc.env, tc.args...)
			if res.code != 0 {
				t.Fatalf("exit %d: %s", res.code, res.output())
			}
			recorded := tree.recorded(t)
			if len(recorded) == 0 || pypiLabel(recorded[0]) != "dirname" {
				t.Fatal("the script's first child is not the lookup of its own directory")
			}
			// The names alone, so that a failure prints no environment.
			var inherited []string
			for _, name := range []string{"PYPI_TOKEN", "ACTIONS_ID_TOKEN_REQUEST_URL", "ACTIONS_ID_TOKEN_REQUEST_TOKEN"} {
				if _, ok := recorded[0].Env[name]; ok {
					inherited = append(inherited, name)
				}
			}
			if len(inherited) != 0 {
				t.Errorf("the script's first child inherits %q", inherited)
			}
		})
	}
}

// TestPublishPypi_EveryRequest_IsHTTPSAloneBoundedAndFailsOnAnHTTPError
// verifies the options of the three requests.
func TestPublishPypi_EveryRequest_IsHTTPSAloneBoundedAndFailsOnAnHTTPError(t *testing.T) {
	tree := newPypiTree(t)
	tree.writeWheels(t, pypiVersion)
	res := tree.run(t, pypiTrusted(nil), "--no-assemble", "--trusted-publishing")
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.output())
	}
	var requests []pypiCall
	for _, call := range tree.calls(t) {
		if call.Tool == "curl" {
			requests = append(requests, call)
		}
	}
	if len(requests) != 3 {
		t.Fatalf("%d requests, want 3: %q", len(requests), tree.steps(t))
	}
	for _, call := range requests {
		t.Run(pypiLabel(call), func(t *testing.T) {
			if !hasPair(call.Argv, "--proto", "=https") {
				t.Error("another protocol than https may be spoken")
			}
			if !hasPair(call.Argv, "--max-time", "30") {
				t.Error("a request that hangs does not end")
			}
			if !slices.Contains(call.Argv, "--fail-with-body") {
				t.Error("an HTTP error does not fail with PyPI's reasons written out")
			}
			if slices.Contains(call.Argv, "-L") || slices.Contains(call.Argv, "--location") {
				t.Error("a redirect is followed")
			}
		})
	}
}

// TestPublishPypi_RequestURLWithoutAQuery_TakesTheAudienceAsItsQuery
// verifies the audience is appended as the query of a request URL that
// carries none, and that the signer is handed the URL as the job gave it.
func TestPublishPypi_RequestURLWithoutAQuery_TakesTheAudienceAsItsQuery(t *testing.T) {
	tree := newPypiTree(t)
	tree.writeWheels(t, pypiVersion)
	res := tree.run(t, pypiTrusted(map[string]string{"ACTIONS_ID_TOKEN_REQUEST_URL": pypiIdentity}), "--no-assemble", "--trusted-publishing")
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.output())
	}
	if argv := tree.call(t, "curl "+pypiIdentity).Argv; !slices.Contains(argv, pypiIdentity+"?audience=pypi") {
		t.Errorf("the identity request is %q", argv)
	}
	if got := tree.call(t, "pypi_attestations sign").Env["ACTIONS_ID_TOKEN_REQUEST_URL"]; got != pypiIdentity {
		t.Errorf("the signer is handed %s", got)
	}
}

// TestPublishPypi_Tokens_AreMaskedOnGitHubActionsAndNeverPrintedOffIt
// verifies what the job log carries.
func TestPublishPypi_Tokens_AreMaskedOnGitHubActionsAndNeverPrintedOffIt(t *testing.T) {
	t.Run("on GitHub Actions the job log masks both tokens", func(t *testing.T) {
		tree := newPypiTree(t)
		tree.writeWheels(t, pypiVersion)
		res := tree.run(t, pypiTrusted(map[string]string{"GITHUB_ACTIONS": "true"}), "--no-assemble", "--trusted-publishing")
		if res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.output())
		}
		lines := strings.Split(res.stdout, "\n")
		for _, token := range []string{pypiOIDCToken, pypiMinted} {
			if !slices.Contains(lines, "::add-mask::"+token) {
				t.Error("a token is not masked")
			}
		}
	})
	t.Run("off GitHub Actions no token is printed", func(t *testing.T) {
		tree := newPypiTree(t)
		tree.writeWheels(t, pypiVersion)
		res := tree.run(t, pypiTrusted(nil), "--no-assemble", "--trusted-publishing")
		if res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.output())
		}
		for _, secret := range pypiSecrets {
			if strings.Contains(res.output(), secret) {
				t.Error("a credential is printed")
			}
		}
	})
}

// TestPublishPypi_RefusalOnTheWayToTheUpload_StopsBeforeTwineStarts verifies
// that each refusal stops the run with what the script says and before the
// first step it must not reach.
func TestPublishPypi_RefusalOnTheWayToTheUpload_StopsBeforeTwineStarts(t *testing.T) {
	refusal := `{"message": "Token request failed", "errors": [{"code": "invalid-publisher", "description": "valid token, but no corresponding publisher"}]}`
	identity, mint := "curl "+pypiIdentity, "curl "+pypiMintURL
	for _, tc := range []struct {
		name      string
		answers   map[string]string
		said      string
		unreached string
	}{
		{name: "the audience cannot be read", answers: map[string]string{"STANDIN_AUDIENCE_STATUS": "503"}, unreached: identity},
		{name: "the audience answer names none", answers: map[string]string{"STANDIN_AUDIENCE_BODY": `{"message": "gone"}`}, said: "carries no audience", unreached: identity},
		{name: "the audience is not a plain word", answers: map[string]string{"STANDIN_AUDIENCE_BODY": `{"audience": "pypi&audience=x"}`}, said: "is not an audience", unreached: identity},
		{name: "the job's token answer carries none", answers: map[string]string{"STANDIN_OIDC_BODY": `{"count": 0}`}, said: "carries no value", unreached: mint},
		{name: "the job's token is not a JWT", answers: map[string]string{"STANDIN_OIDC_BODY": `{"count": 1, "value": "a\"b"}`}, said: "is not a JWT", unreached: mint},
		{name: "pypi refuses the mint", answers: map[string]string{"STANDIN_MINT_STATUS": "422", "STANDIN_MINT_BODY": refusal}, said: "invalid-publisher: valid token, but no corresponding publisher", unreached: "twine upload"},
		{name: "the mint answer carries no token", answers: map[string]string{"STANDIN_MINT_BODY": `{"success": true}`}, said: "carries no token", unreached: "twine upload"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newPypiTree(t)
			tree.writeWheels(t, pypiVersion)
			res := tree.run(t, pypiTrusted(tc.answers), "--no-assemble", "--trusted-publishing")
			if res.code == 0 {
				t.Errorf("exit 0: %s", res.output())
			}
			steps := tree.steps(t)
			if slices.Contains(steps, tc.unreached) || slices.Contains(steps, "twine upload") {
				t.Errorf("the run went on to %q", steps)
			}
			if tc.said != "" && !strings.Contains(res.stderr, tc.said) {
				t.Errorf("stderr does not say %q: %s", tc.said, res.stderr)
			}
		})
	}
}

// TestPublishPypi_SigningFailure_MintsNothing verifies that a signer that
// fails, or writes no attestation, stops the run before any request.
func TestPublishPypi_SigningFailure_MintsNothing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		answers map[string]string
		said    string
	}{
		{name: "the signer fails", answers: map[string]string{"STANDIN_SIGN_EXIT": "1"}},
		{name: "the signer writes no attestation", answers: map[string]string{"STANDIN_SIGN_WRITES": "nothing"}, said: "pypi-attestations wrote no"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newPypiTree(t)
			tree.writeWheels(t, pypiVersion)
			res := tree.run(t, pypiTrusted(tc.answers), "--no-assemble", "--trusted-publishing")
			if res.code == 0 {
				t.Errorf("exit 0: %s", res.output())
			}
			for _, step := range tree.steps(t) {
				if strings.HasPrefix(step, "curl") || step == "twine upload" {
					t.Errorf("the run went on to %s", step)
				}
			}
			if tc.said != "" && !strings.Contains(res.stderr, tc.said) {
				t.Errorf("stderr does not say %q: %s", tc.said, res.stderr)
			}
		})
	}
}

// TestPublishPypi_Rehearsal_InstallsAndChecksAndStopsBeforeTheMint verifies
// --dry-run.
func TestPublishPypi_Rehearsal_InstallsAndChecksAndStopsBeforeTheMint(t *testing.T) {
	tree := newPypiTree(t)
	tree.writeWheels(t, pypiVersion)
	res := tree.run(t, pypiTrusted(nil), "--no-assemble", "--trusted-publishing", "--dry-run")
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.output())
	}
	if got, want := tree.steps(t), []string{"python3 -m venv", "pip install", "twine check"}; !slices.Equal(got, want) {
		t.Errorf("steps = %q, want %q", got, want)
	}
	if !strings.Contains(res.stdout, "nothing was minted, signed or uploaded") {
		t.Errorf("stdout does not say nothing was published: %s", res.stdout)
	}
	entries, err := os.ReadDir(tree.wheelhouse)
	if err != nil {
		t.Fatalf("reading the wheelhouse: %v", err)
	}
	var got, want []string
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	for _, wheel := range tree.wheels() {
		want = append(want, filepath.Base(wheel))
	}
	if !slices.Equal(got, want) {
		t.Errorf("the wheelhouse holds %q, want %q", got, want)
	}
}

// TestPublishPypi_RefusalBeforeAnythingRuns_StartsNoChild verifies the
// refusals the script makes from its arguments and environment alone.
func TestPublishPypi_RefusalBeforeAnythingRuns_StartsNoChild(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		args []string
		code int
		said string
	}{
		{name: "trusted publishing without the job's identity", args: []string{"--no-assemble", "--trusted-publishing", "--dry-run"}, code: 1, said: "id-token: write"},
		{name: "trusted publishing with the request URL alone", env: map[string]string{"ACTIONS_ID_TOKEN_REQUEST_URL": pypiRequestURL}, args: []string{"--no-assemble", "--trusted-publishing", "--dry-run"}, code: 1, said: "id-token: write"},
		{name: "trusted publishing with the request token alone", env: map[string]string{"ACTIONS_ID_TOKEN_REQUEST_TOKEN": pypiRequestToken}, args: []string{"--no-assemble", "--trusted-publishing", "--dry-run"}, code: 1, said: "id-token: write"},
		{name: "trusted publishing beside a stored token", env: pypiTrusted(map[string]string{"PYPI_TOKEN": pypiStored}), args: []string{"--no-assemble", "--trusted-publishing"}, code: 2, said: "PYPI_TOKEN is set"},
		{name: "an upload without a token", args: []string{"--no-assemble"}, code: 1, said: "PYPI_TOKEN is not set"},
		{name: "an unknown option", args: []string{"--skip-existing"}, code: 2, said: "unknown option: --skip-existing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newPypiTree(t)
			tree.writeWheels(t, pypiVersion)
			res := tree.run(t, tc.env, tc.args...)
			if res.code != tc.code {
				t.Errorf("exit %d, want %d: %s", res.code, tc.code, res.output())
			}
			if !strings.Contains(res.stderr, tc.said) {
				t.Errorf("stderr does not say %q: %s", tc.said, res.stderr)
			}
			if got := tree.calls(t); len(got) != 0 {
				t.Errorf("%d calls were made", len(got))
			}
		})
	}
}

// TestPublishPypi_StoredToken_UploadsWithoutAttestationsAndReachesTwineAlone
// verifies the upload with a stored token.
func TestPublishPypi_StoredToken_UploadsWithoutAttestationsAndReachesTwineAlone(t *testing.T) {
	tree := newPypiTree(t)
	tree.writeWheels(t, pypiVersion)
	res := tree.run(t, map[string]string{"PYPI_TOKEN": pypiStored}, "--no-assemble")
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.output())
	}
	if got, want := tree.steps(t), []string{"python3 -m venv", "pip install", "twine check", "twine upload"}; !slices.Equal(got, want) {
		t.Fatalf("steps = %q, want %q", got, want)
	}
	upload := tree.call(t, "twine upload")
	argv := upload.Argv[3:]
	if slices.Contains(argv, "--attestations") || !slices.Contains(argv, "--skip-existing") {
		t.Errorf("twine upload %q", argv)
	}
	if got := after(t, argv, "--repository-url"); got != pypiUploadURL {
		t.Errorf("twine uploads to %s", got)
	}
	if got := tree.underWheelhouse(argv); !slices.Equal(got, tree.wheels()) {
		t.Errorf("uploaded %q, want %q", got, tree.wheels())
	}
	if upload.Env["TWINE_PASSWORD"] != pypiStored {
		t.Error("twine is not handed the stored token")
	}
	if got := tree.holders(t, pypiStored); !slices.Equal(got, []string{"twine upload"}) {
		t.Errorf("the stored token is in the environment of %q", got)
	}
	for _, call := range tree.calls(t) {
		if strings.Contains(strings.Join(call.Argv, " "), pypiStored) {
			t.Errorf("%s carries the stored token on its command line", pypiLabel(call))
		}
	}
}

// TestPublishPypi_Assembling_BuildsAndValidatesTheWheelhouseFirst verifies
// the run without --no-assemble: built and validated by cmd/release_packages,
// refused without it, and stopped by a wheelhouse that fails validation.
func TestPublishPypi_Assembling_BuildsAndValidatesTheWheelhouseFirst(t *testing.T) {
	t.Run("the wheelhouse is built and validated first", func(t *testing.T) {
		tree := newPypiTree(t)
		res := tree.run(t, nil, "--dry-run")
		if res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.output())
		}
		steps := []string{"release_packages pypi", "release_packages validate-pypi", "python3 -m venv", "pip install", "twine check"}
		if got := tree.steps(t); !slices.Equal(got, steps) {
			t.Fatalf("steps = %q, want %q", got, steps)
		}
		calls := tree.nonJSONCalls(t)
		if got, want := calls[0].Argv[1:], []string{"--binaries", filepath.Join(tree.work, "dist"), "--version", pypiVersion, "--out", tree.wheelhouse}; !slices.Equal(got, want) {
			t.Errorf("pypi %q, want %q", got, want)
		}
		if got, want := calls[1].Argv[1:], []string{"--wheels", tree.wheelhouse, "--version", pypiVersion}; !slices.Equal(got, want) {
			t.Errorf("validate-pypi %q, want %q", got, want)
		}
	})
	t.Run("without the tool nothing runs", func(t *testing.T) {
		tree := newPypiTree(t)
		res := tree.run(t, map[string]string{"RELEASE_PACKAGES": ""}, "--dry-run")
		if res.code != 1 {
			t.Errorf("exit %d, want 1: %s", res.code, res.output())
		}
		if !strings.Contains(res.stderr, "set RELEASE_PACKAGES to a build of cmd/release_packages") {
			t.Errorf("stderr: %s", res.stderr)
		}
		if got := tree.nonJSONCalls(t); len(got) != 0 {
			t.Errorf("%d calls were made", len(got))
		}
	})
	t.Run("a wheelhouse that fails validation installs nothing", func(t *testing.T) {
		tree := newPypiTree(t)
		res := tree.run(t, map[string]string{"STANDIN_VALIDATE_EXIT": "1"}, "--dry-run")
		if res.code == 0 {
			t.Errorf("exit 0: %s", res.output())
		}
		if slices.Contains(tree.steps(t), "python3 -m venv") {
			t.Error("the venv was created")
		}
	})
}

// pypiLayout lays out the wheelhouse of one case.
type pypiLayout func(t *testing.T, tree *pypiTree)

// pypiWheelhouseCase is one wheelhouse --no-assemble refuses: what it holds,
// the environment of the run (a token makes it a real one rather than a
// rehearsal) and what the refusal says.
type pypiWheelhouseCase struct {
	name   string
	layout pypiLayout
	env    map[string]string
	said   string
}

// pypiWheelhouseCases are the wheelhouses --no-assemble refuses.
func pypiWheelhouseCases() []pypiWheelhouseCase {
	notARegularFile := "holds no wheel " + pypiDist + "-" + pypiVersion + "-py3-none-" + slices.Sorted(slices.Values(pypiTags))[0] + ".whl as a regular file"
	cases := []pypiWheelhouseCase{
		{name: "no wheelhouse", layout: func(*testing.T, *pypiTree) {}, said: "does not exist"},
		{name: "an empty wheelhouse", layout: pypiEmptyWheelhouse, said: "holds no wheel"},
		{name: "a wheel of another version", layout: pypiExtraFiles(pypiDist + "-9.8.6-py3-none-win_amd64.whl"), said: pypiDist + "-9.8.6-py3-none"},
		{name: "an attestation left behind", layout: pypiExtraFiles(pypiDist + "-" + pypiVersion + "-py3-none-win_amd64.whl.publish.attestation"), said: "publish.attestation"},
		{name: "a hidden file", layout: pypiExtraFiles(".partial"), said: ".partial"},
		{name: "a wheel of a tag the build does not make", layout: pypiExtraFiles(pypiDist + "-" + pypiVersion + "-py3-none-linux_riscv64.whl"), said: "linux_riscv64"},
		{name: "a directory where a wheel belongs", layout: pypiDirectoryForAWheel, said: notARegularFile},
		{name: "a symbolic link where a wheel belongs", layout: pypiSymlinkForAWheel, said: notARegularFile},
	}
	// The build stops at the first release binary it cannot find and leaves
	// the wheels it built before it, with nothing else beside them.
	for _, tag := range pypiTags {
		cases = append(cases, pypiWheelhouseCase{
			name: "a wheelhouse missing " + tag, layout: pypiMissingWheel(tag), env: map[string]string{"PYPI_TOKEN": pypiStored},
			said: "holds no wheel " + pypiDist + "-" + pypiVersion + "-py3-none-" + tag + ".whl as a regular file",
		})
	}
	return cases
}

// pypiExtraFiles is the six wheels and the files names.
func pypiExtraFiles(names ...string) pypiLayout {
	return func(t *testing.T, tree *pypiTree) {
		t.Helper()
		tree.writeWheels(t, pypiVersion, names...)
	}
}

// pypiMissingWheel is the six wheels but the one of tag.
func pypiMissingWheel(tag string) pypiLayout {
	return func(t *testing.T, tree *pypiTree) {
		t.Helper()
		tree.writeWheels(t, pypiVersion)
		if err := os.Remove(filepath.Join(tree.wheelhouse, pypiDist+"-"+pypiVersion+"-py3-none-"+tag+".whl")); err != nil {
			t.Fatalf("removing a wheel: %v", err)
		}
	}
}

// pypiEmptyWheelhouse is a wheelhouse that holds nothing.
func pypiEmptyWheelhouse(t *testing.T, tree *pypiTree) {
	t.Helper()
	if err := os.MkdirAll(tree.wheelhouse, 0o750); err != nil {
		t.Fatalf("creating the wheelhouse: %v", err)
	}
}

// pypiDirectoryForAWheel is the six wheels with a directory in the place
// of the first.
func pypiDirectoryForAWheel(t *testing.T, tree *pypiTree) {
	t.Helper()
	tree.writeWheels(t, pypiVersion)
	wheel := tree.wheels()[0]
	if err := os.Remove(wheel); err != nil {
		t.Fatalf("removing a wheel: %v", err)
	}
	if err := os.Mkdir(wheel, 0o750); err != nil {
		t.Fatalf("creating a directory: %v", err)
	}
}

// pypiSymlinkForAWheel is the six wheels with the first a symbolic link to
// a wheel outside the wheelhouse.
func pypiSymlinkForAWheel(t *testing.T, tree *pypiTree) {
	t.Helper()
	tree.writeWheels(t, pypiVersion)
	wheel := tree.wheels()[0]
	elsewhere := filepath.Join(tree.work, "elsewhere.whl")
	if err := os.Rename(wheel, elsewhere); err != nil {
		t.Fatalf("moving a wheel: %v", err)
	}
	if err := os.Symlink(elsewhere, wheel); err != nil {
		t.Fatalf("linking a wheel: %v", err)
	}
}

// TestPublishPypi_NoAssemble_RefusesAWheelhouseOfAnythingButTheSixWheels
// verifies the wheelhouse check of --no-assemble.
func TestPublishPypi_NoAssemble_RefusesAWheelhouseOfAnythingButTheSixWheels(t *testing.T) {
	for _, tc := range pypiWheelhouseCases() {
		t.Run(tc.name, func(t *testing.T) {
			tree := newPypiTree(t)
			tc.layout(t, tree)
			args := []string{"--no-assemble", "--dry-run"}
			if tc.env != nil {
				args = []string{"--no-assemble"}
			}
			res := tree.run(t, tc.env, args...)
			if res.code != 1 {
				t.Errorf("exit %d, want 1: %s", res.code, res.output())
			}
			if !strings.Contains(res.stderr, tc.said) {
				t.Errorf("stderr does not say %q: %s", tc.said, res.stderr)
			}
			if got := tree.calls(t); len(got) != 0 {
				t.Errorf("%d calls were made", len(got))
			}
		})
	}
}

// TestPublishPypi_PlatformTags_AreTheSixReleasePackagesBuilds holds the tags
// these cases use to the ones cmd/release_packages builds.
func TestPublishPypi_PlatformTags_AreTheSixReleasePackagesBuilds(t *testing.T) {
	source := readFile(t, rootPath(t, "cmd", "release_packages", "packages.go"))
	var required []string
	for _, match := range regexp.MustCompile(`wheelTag: "([^"]+)"`).FindAllStringSubmatch(source, -1) {
		required = append(required, match[1])
	}
	if got, want := slices.Sorted(slices.Values(pypiTags)), slices.Sorted(slices.Values(required)); !slices.Equal(got, want) {
		t.Errorf("the tags here are %q, cmd/release_packages builds %q", got, want)
	}
}

// TestPublishPypi_Script_PassesShellcheck runs shellcheck on the script.
func TestPublishPypi_Script_PassesShellcheck(t *testing.T) {
	shellcheck := requireShellcheck(t)
	res := run(t, invocation{argv: []string{shellcheck, rootPath(t, "scripts", "publish-pypi.sh")}, env: os.Environ()})
	if res.code != 0 {
		t.Errorf("shellcheck: %s", res.output())
	}
}
