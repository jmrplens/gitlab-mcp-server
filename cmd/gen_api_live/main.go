// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/provenance"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cmdutil"
)

// Floors below which the record is not describing a GitLab.
//
// They exist for one failure this cannot otherwise see: an introspection that
// half ran, or a boot whose classes were not all loaded, produces a smaller
// record rather than an error, and a smaller record reads downstream as GitLab
// having stopped sending things. Each is far under the figures a real instance
// gives (582 entities, 7317 fields, 2110 routes, 264 features on 19.3.1-ee) so
// an ordinary release-to-release change never trips one.
const (
	minEntities = 400
	minFields   = 5000
	minRoutes   = 1500
	minFeatures = 150
)

// dumped is the introspection as it leaves the container, before this command
// wraps it with provenance. It is a type of its own so the digest is taken
// over exactly what the script produced.
type dumped struct {
	SchemaVersion int                       `json:"schema_version"`
	Version       string                    `json:"gitlab_version"`
	Revision      string                    `json:"gitlab_revision"`
	Entities      map[string]apilive.Entity `json:"entities"`
	Routes        []apilive.Route           `json:"routes"`
	Features      map[string]string         `json:"features"`
	Granular      *apilive.Granular         `json:"granular"`
	GraphQLAuthz  *apilive.GraphQLAuthz     `json:"graphql_authz"`
	// KeysetPaginators is the probe of GitLab's keyset paginators; each
	// route's own keyset sites travel on the route.
	KeysetPaginators map[string][]string `json:"keyset_paginators"`
}

// runner boots a GitLab and runs the introspection inside it. It is a variable
// so a test exercises everything around the boot without one: the boot is the
// only part that needs Docker, and it is not the part that gets a rule wrong.
var runner = dockerRun

// interrupted is a context that ends on the first interrupt, so a boot a
// person gave up on tears its container down instead of leaving three
// gigabytes running. Seamed for the tests, which never wait on a signal.
var interrupted = func() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// Seams over the two things main does that a test cannot follow it into:
// ending the process, and resolving the record's home inside whichever
// checkout this is being run from. Both are variables so every dispatch below
// can be driven without exiting the test binary or writing into the
// repository the test is running in.
var (
	osExit           = os.Exit
	defaultRecordDir = repositoryRecordDir
)

func main() {
	osExit(runMain(os.Args))
}

// runMain parses the flags, dispatches, and returns the process exit code.
//
// It takes its arguments and builds its own flag set rather than reading
// os.Args and flag.CommandLine, so a test can drive both dispatches and every
// way the parse ends. ContinueOnError for the same reason: a flag nobody can
// parse becomes an exit code this function returns rather than an os.Exit
// inside the flag package that the seam above never sees. By the time Parse
// returns, the flag set has already written the error and the usage to
// stderr, and -h is the one parse failure that ends clean, which is what
// ExitOnError did for both.
func runMain(args []string) int {
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	var (
		check  = fs.Bool("check", false, "verify the committed record without Docker and without network, and exit non-zero when it cannot be rested on")
		dump   = fs.String("dump", "", "build the record from an introspection dump already on disk instead of booting")
		digest = fs.String("digest", "", "with -dump, the repository digest of the image the dump was taken from")
		image  = fs.String("image", "gitlab/gitlab-ee:latest", "image to boot; Enterprise, because its entity set is the superset")
		keep   = fs.Bool("keep", false, "leave the container running afterwards")
		dir    = fs.String("dir", "", "directory holding the record (default: the repository's docs/development)")
	)
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	recordDir := *dir
	if recordDir == "" {
		resolved, err := defaultRecordDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		recordDir = resolved
	}

	// The message alone and not a panic over it: both of these fail on
	// something the person running them acts on — regenerate the record, or
	// boot a GitLab that answers — and a stack trace would bury it.
	if *check {
		if err := runCheck(recordDir, time.Now()); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		return 0
	}
	if err := runGenerate(recordDir, dumpFrom{path: *dump, digest: *digest}, *image, *keep); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	return 0
}

// repositoryRecordDir is where the record lives when -dir names nothing: the
// docs/development of the checkout this command was run from.
//
// It returns the error rather than panicking through cmdutil.Must, because the
// one way it fails is being run from outside a checkout, which is exactly the
// class Must's own documentation excludes: whoever ran it acts on it, by
// passing -dir or by running it from the repository. A panic would answer that
// with a stack trace and an exit code this command never chose.
func repositoryRecordDir() (string, error) {
	root, err := cmdutil.RepositoryRoot(".")
	if err != nil {
		return "", fmt.Errorf("find the checkout holding the record (pass -dir to name it): %w", err)
	}
	return filepath.Join(root, apilive.DefaultDir), nil
}

// runCheck gates the committed record. It reads one file and asks nothing of
// the network, because this is what CI and a contributor run.
func runCheck(dir string, now time.Time) error {
	doc, err := apilive.Read(dir)
	if err != nil {
		return err
	}

	problems := append(floorProblems(doc), conditionProblems(doc)...)
	problems = append(problems, authorizationProblems(doc)...)
	problems = append(problems, keysetProblems(doc)...)
	problems = append(problems, authenticationProblems(doc)...)
	problems = append(problems, valuesProblems(doc)...)
	problems = append(problems, countProblems(doc)...)
	problems = append(problems, provenance.Problems(provenance.Subject{
		Noun: "live API record",
		Consequence: "it can no longer say what a current GitLab sends, and the fields an audit " +
			"reports missing may be ones a newer release added or removed; regenerate it with make gen-api-live",
	}, doc.Source.RetrievedAt, now)...)

	if len(problems) > 0 {
		return fmt.Errorf("the live API record cannot be rested on:\n  %s", strings.Join(problems, "\n  "))
	}
	report(doc)
	return nil
}

// report prints the provenance, the fine-grained figures, the keyset count,
// the authentication count and the values count, the five lines a person
// reading a regeneration or a gate needs to judge the record.
//
// A public set the introspection could not evaluate is said here rather than
// refused: a record without one is a legitimate record, and every reader then
// lets GitLab judge a public read, but nobody should find that out from a
// filter's behavior.
func report(doc apilive.Document) {
	fmt.Printf("gen_api_live: %s\n", doc.Source)
	fmt.Printf("gen_api_live: %s\n", doc.Source.AuthorizationCounts)
	fmt.Printf("gen_api_live: %s\n", keysetSummary(doc))
	fmt.Printf("gen_api_live: %s\n", authenticationSummary(doc))
	fmt.Printf("gen_api_live: %s\n", valuesSummary(doc))
	if doc.Granular != nil && doc.Granular.PublicAnonymous == nil {
		fmt.Printf("gen_api_live: no public anonymous set: %s\n", doc.Granular.PublicAnonymousError)
	}
}

// floorProblems reports the ways the record is too small to be a GitLab.
func floorProblems(doc apilive.Document) []string {
	var problems []string
	for _, floor := range []struct {
		what  string
		got   int
		least int
	}{
		{"entities", len(doc.Entities), minEntities},
		{"exposed fields", doc.FieldCount(), minFields},
		{"routes", len(doc.Routes), minRoutes},
		{"licensed features", len(doc.Features), minFeatures},
	} {
		if floor.got < floor.least {
			problems = append(problems, fmt.Sprintf(
				"it holds %d %s and a GitLab has at least %d: the introspection did not finish, or it ran against something that is not a GitLab",
				floor.got, floor.what, floor.least,
			))
		}
	}
	// An entity that refused to describe itself is recorded rather than
	// dropped, so it is visible here rather than reading as one GitLab does
	// not have.
	var refused []string
	for _, name := range doc.Names() {
		if doc.Entities[name].Error != "" {
			refused = append(refused, name)
		}
	}
	if len(refused) > 0 {
		problems = append(problems, fmt.Sprintf(
			"%d entities refused to describe themselves (%s): the record understates what GitLab sends",
			len(refused), strings.Join(refused, ", "),
		))
	}
	return problems
}

// sourceFigure is one figure of the source block beside the figure the
// record's content gives.
type sourceFigure struct {
	name            string
	stored, counted int64
}

// countProblems holds the figures the source block carries to the content
// they count.
//
// The generator writes them from the content and every passing run prints them
// as the record's own, while the floors recount the content and never read
// them, so a hand edit, or a generator that counted one thing and wrote
// another, would pass and then be reported as what the record holds. The
// fine-grained figures are walked by reflection, so a figure added to
// [apilive.AuthorizationCounts] later is held without anybody listing it here.
func countProblems(doc apilive.Document) []string {
	figures := []sourceFigure{
		{"entities", int64(doc.Source.Entities), int64(len(doc.Entities))},
		{"fields", int64(doc.Source.Fields), int64(doc.FieldCount())},
		{"routes", int64(doc.Source.Routes), int64(len(doc.Routes))},
		{"features", int64(doc.Source.Features), int64(len(doc.Features))},
	}
	stored, counted := reflect.ValueOf(doc.Source.AuthorizationCounts), reflect.ValueOf(doc.CountAuthorization())
	for i := range stored.NumField() {
		name, _, _ := strings.Cut(stored.Type().Field(i).Tag.Get("json"), ",")
		figures = append(figures, sourceFigure{name, stored.Field(i).Int(), counted.Field(i).Int()})
	}
	// After the fine-grained figures, where the source block holds them.
	figures = append(figures,
		sourceFigure{"keyset_routes", int64(doc.Source.KeysetRoutes), int64(doc.KeysetRoutes())},
		sourceFigure{"authenticating_routes", int64(doc.Source.AuthenticatingRoutes), int64(doc.AuthenticatingRoutes())},
		sourceFigure{"valued_params", int64(doc.Source.ValuedParams), int64(doc.ValuedParams())},
	)
	var differing []string
	for _, figure := range figures {
		if figure.stored != figure.counted {
			differing = append(differing, fmt.Sprintf("%s says %d and it holds %d", figure.name, figure.stored, figure.counted))
		}
	}
	if len(differing) == 0 {
		return nil
	}
	return []string{fmt.Sprintf(
		"its source block disagrees with what it holds (%s): the figures this gate reports would not be the record's, "+
			"and only a regeneration writes them (make gen-api-live)",
		strings.Join(differing, "; "),
	)}
}

// conditionProblems reports the conditions that say nothing about what they
// test, naming each by entity, field and kind in the order a reader would look
// them up.
//
// A record of GitLab 19.3.1-ee held 41 of them, every hash and every symbol
// condition, because the introspection read one out of an instance variable
// grape-entity never sets and had nowhere to put the other. Each was the only
// gate on its field, so 41 fields GitLab sends only when an option or a
// license is present read downstream as sent on every response, and nothing
// here looked inside a condition. A kind the script does not know produces the
// same thing, which is why this refuses the shape rather than the two kinds
// that happened to cause it.
func conditionProblems(doc apilive.Document) []string {
	var unreadable []string
	for _, name := range doc.Names() {
		for _, field := range doc.Entities[name].Fields {
			for _, condition := range field.Conditions {
				if !condition.Readable() {
					unreadable = append(unreadable, fmt.Sprintf("%s.%s %s", name, field.Name, condition.Kind))
				}
			}
		}
	}
	if len(unreadable) == 0 {
		return nil
	}
	subject := "conditions carry"
	if len(unreadable) == 1 {
		subject = "condition carries"
	}
	return []string{fmt.Sprintf(
		"%d %s neither text, hash nor symbol (%s): introspect.rb met a condition it does not read, "+
			"and an audit can report the field it gates as gated but never by what",
		len(unreadable), subject, strings.Join(unreadable, ", "),
	)}
}

// dumpFrom is an introspection already taken, and where it was taken from.
//
// The digest travels beside the path because the split this flag exists for is
// a split across machines: the boot happens where there is memory for a GitLab
// and the record is built in the checkout, and only the first of those two can
// ask Docker what the image really was. Without it a record built this way
// silently names a tag and no digest, which is the one provenance field a tag
// cannot replace.
type dumpFrom struct {
	path   string
	digest string
}

// runGenerate produces the record, from a dump on disk or from a boot.
func runGenerate(dir string, dump dumpFrom, image string, keep bool) error {
	raw, source, err := introspection(dump, image, keep)
	if err != nil {
		return err
	}

	var payload dumped
	if decodeErr := json.Unmarshal(raw, &payload); decodeErr != nil {
		return fmt.Errorf("decoding the introspection: %w", decodeErr)
	}
	if payload.SchemaVersion != apilive.SchemaVersion {
		return fmt.Errorf(
			"the introspection is schema version %d and this build writes version %d: the script and the command moved apart",
			payload.SchemaVersion, apilive.SchemaVersion,
		)
	}

	digest := sha256.Sum256(raw)
	doc := apilive.Document{
		SchemaVersion: apilive.SchemaVersion,
		Note: "What a booted GitLab says its own REST API is: every Grape entity with the fields it exposes " +
			"and the condition each is gated by, every mounted route with its declared entity, params and the values each admits, " +
			"fine-grained authorization, the places its code serves a keyset page and the place it refuses an " +
			"anonymous request, the licensed feature table, " +
			"the fine-grained permission vocabulary, what each GraphQL type, mutation and field demands of a " +
			"fine-grained token, and the parameter each keyset paginator's next link names. Generated by " +
			"cmd/gen_api_live, which boots a released image and asks the loaded application; do not edit by hand.",
		Source: apilive.Source{
			Image:       source.image,
			Digest:      source.digest,
			Version:     payload.Version,
			Revision:    payload.Revision,
			RetrievedAt: time.Now().UTC().Format(time.DateOnly),
			SHA256:      hex.EncodeToString(digest[:]),
			Entities:    len(payload.Entities),
			Routes:      len(payload.Routes),
			Features:    len(payload.Features),
		},
		Entities:         payload.Entities,
		Routes:           payload.Routes,
		Features:         payload.Features,
		Granular:         payload.Granular,
		GraphQLAuthz:     payload.GraphQLAuthz,
		KeysetPaginators: payload.KeysetPaginators,
	}
	doc.Source.Fields = doc.FieldCount()
	doc.Source.AuthorizationCounts = doc.CountAuthorization()
	doc.Source.KeysetRoutes = doc.KeysetRoutes()
	doc.Source.AuthenticatingRoutes = doc.AuthenticatingRoutes()
	doc.Source.ValuedParams = doc.ValuedParams()

	if problems := floorProblems(doc); len(problems) > 0 {
		return fmt.Errorf("refusing to write a record that is not a GitLab:\n  %s", strings.Join(problems, "\n  "))
	}
	// Refused here as well as by -check, and after the floors: the record is a
	// GitLab, it just says less than the script could have read, and the only
	// fix is teaching the script and booting again. Written, it would be a
	// record the gate refuses sitting in a checkout nobody meant to break.
	if problems := conditionProblems(doc); len(problems) > 0 {
		return fmt.Errorf("refusing to write a record whose conditions cannot be read:\n  %s", strings.Join(problems, "\n  "))
	}
	// The same reasoning for the fine-grained half: a shape the script met and
	// does not read is fixed by teaching the script, never by writing it down.
	if problems := authorizationProblems(doc); len(problems) > 0 {
		return fmt.Errorf("refusing to write a record whose fine-grained authorization cannot be read:\n  %s", strings.Join(problems, "\n  "))
	}
	// And for the keyset half, whose last rule is the one that matters most
	// here: a route declaring a cursor the walk found nothing for is fixed by
	// teaching the walk, and written down it would read as paged by offset.
	if problems := keysetProblems(doc); len(problems) > 0 {
		return fmt.Errorf("refusing to write a record whose keyset pagination cannot be read:\n  %s", strings.Join(problems, "\n  "))
	}
	// And for the authentication half: a walk that recorded too little would
	// hand a reader every route it lost as a public read again.
	if problems := authenticationProblems(doc); len(problems) > 0 {
		return fmt.Errorf("refusing to write a record whose authentication cannot be read:\n  %s", strings.Join(problems, "\n  "))
	}
	// And for the values half: a record without them would hold every
	// published enum to nothing, which reads as every one agreeing with GitLab.
	if problems := valuesProblems(doc); len(problems) > 0 {
		return fmt.Errorf("refusing to write a record whose param values cannot be read:\n  %s", strings.Join(problems, "\n  "))
	}

	if writeErr := apilive.Write(dir, doc); writeErr != nil {
		return writeErr
	}
	report(doc)
	return nil
}

// origin is where an introspection came from, for the record's provenance.
type origin struct {
	image  string
	digest string
}

// introspection returns the script's output, from a dump on disk when one is
// named and from a boot otherwise.
//
// A dump is not a convenience: it separates the part that needs Docker from
// the part that has rules in it, so the second can be tested and re-run
// without the first.
func introspection(dump dumpFrom, image string, keep bool) ([]byte, origin, error) {
	if dump.path != "" {
		raw, err := os.ReadFile(dump.path)
		if err != nil {
			return nil, origin{}, fmt.Errorf("reading the introspection dump: %w", err)
		}
		return raw, origin{image: image, digest: dump.digest}, nil
	}
	return runner(image, keep)
}

// containerName is fixed rather than random so a run that died leaves
// something a person can find and remove.
const containerName = "gitlab-mcp-api-live"

// scriptFile is the temp file the introspection script is staged in: exactly
// what the staging below asks of it and nothing more.
//
// It is an interface, and the constructor below a variable, for the same reason
// cmd/server seams the system calls on its socket path: a write that stops
// short, a mode change refused and a close that reports a write the kernel had
// deferred are what a full or dying filesystem does, no filesystem a test can
// build here produces any of them, and the branches that exist to report them
// would otherwise never be exercised at all. The default is the real call, so
// the failure a test *can* build, no temp directory to create in, still goes
// through it.
type scriptFile interface {
	Name() string
	WriteString(string) (int, error)
	Chmod(os.FileMode) error
	Close() error
}

// createScriptFile stages the temp file the script is written to.
var createScriptFile = func() (scriptFile, error) { return os.CreateTemp("", "introspect-*.rb") }

// stagedScriptMode is the mode the staged script is copied in with, which is
// what makes it loadable at all.
//
// docker cp keeps the mode of the file it is handed, and os.CreateTemp makes
// that 0600 and owned by whoever runs this command. gitlab-rails, run as root
// through docker exec, drops to the git user before Rails starts
// (/opt/gitlab/bin/gitlab-rails, chpst -u git:git), so a 0600 copy owned by
// root is one the runner cannot open, and the introspection ends in a
// LoadError naming /tmp/introspect.rb. The script is the one embedded in this
// binary and holds nothing secret, so readable by everyone is the right mode
// rather than a concession.
const stagedScriptMode os.FileMode = 0o644

// stagingScriptErr prefixes each way staging the script can fail, so the four
// read as the one step they are.
const stagingScriptErr = "staging the introspection script: %w"

// dockerRun boots the image, waits for Rails, runs the script inside and
// returns its output.
//
// No license and no fixtures: the Enterprise classes load whatever the license
// says, because a license gates feature_available? when a request is served
// and not when a class is defined. That is what makes this cheap enough to run
// on every GitLab release.
func dockerRun(image string, keep bool) ([]byte, origin, error) {
	docker, err := lookUpDocker()
	if err != nil {
		return nil, origin{}, fmt.Errorf("gen_api_live needs docker to boot %s: %w", image, err)
	}

	ctx, stop := interrupted()
	defer stop()

	_ = docker.command(ctx, "rm", "-f", containerName).Run()
	boot := docker.command(ctx, "run", "-d", "--name", containerName,
		"--shm-size", "256m",
		// Everything a request needs is loaded by Rails; the rest is a boot
		// this waits on for no reason.
		"-e", "GITLAB_OMNIBUS_CONFIG=puma['worker_processes']=0; sidekiq['max_concurrency']=2; "+
			"prometheus_monitoring['enable']=false; gitlab_kas['enable']=false; registry['enable']=false;",
		image)
	if out, bootErr := boot.CombinedOutput(); bootErr != nil {
		return nil, origin{}, fmt.Errorf("booting %s: %w: %s", image, bootErr, strings.TrimSpace(string(out)))
	}
	if !keep {
		// context.WithoutCancel: the teardown has to run even when the reason
		// we are unwinding is that the context ended, which is exactly the
		// interrupt case it exists for.
		defer func() {
			_ = docker.command(context.WithoutCancel(ctx), "rm", "-f", containerName).Run()
		}()
	}

	if waitErr := waitForRails(ctx, docker); waitErr != nil {
		return nil, origin{}, waitErr
	}

	script, err := createScriptFile()
	if err != nil {
		return nil, origin{}, fmt.Errorf(stagingScriptErr, err)
	}
	defer func() { _ = os.Remove(script.Name()) }()
	if _, writeErr := script.WriteString(introspectScript); writeErr != nil {
		return nil, origin{}, fmt.Errorf(stagingScriptErr, writeErr)
	}
	if chmodErr := script.Chmod(stagedScriptMode); chmodErr != nil {
		return nil, origin{}, fmt.Errorf(stagingScriptErr, chmodErr)
	}
	if closeErr := script.Close(); closeErr != nil {
		return nil, origin{}, fmt.Errorf(stagingScriptErr, closeErr)
	}
	if out, copyErr := docker.command(ctx, "cp", script.Name(), containerName+":/tmp/introspect.rb").CombinedOutput(); copyErr != nil {
		return nil, origin{}, fmt.Errorf("copying the introspection script in: %w: %s", copyErr, strings.TrimSpace(string(out)))
	}

	// Only stdout is taken: Rails writes deprecation warnings to stderr and
	// they are not part of the answer.
	run := docker.command(ctx, "exec", containerName, "gitlab-rails", "runner", "/tmp/introspect.rb")
	out, err := run.Output()
	if err != nil {
		return nil, origin{}, fmt.Errorf("running the introspection: %w%s", err, runnerDetail(err))
	}
	return out, origin{image: image, digest: imageDigest(ctx, docker, image)}, nil
}

// runnerDetail is the tail of what the runner wrote to stderr, ready to append
// to the error that reports its exit status, and nothing when it wrote none or
// the failure was not the runner's own exit.
//
// Only stdout is the answer, so stderr is discarded on a good run and carries
// Rails deprecation warnings nobody wants. On a bad one it holds the only
// account of what happened: a script that raises exits 1 and says why there,
// and reporting the status alone leaves a reader with a boot to repeat and
// nothing to go on. Bounded because a Rails backtrace is long and the last
// lines are the ones that name the failure.
//
// The tail is cut with max rather than under a length test: at exactly
// runnerStderrLines lines the cut and the whole are the same text, so a test
// on the boundary could not tell `>` from `>=` and the mutation run would
// report a survivor no test can kill.
func runnerDetail(err error) string {
	var exit *exec.ExitError
	if !errors.As(err, &exit) || len(exit.Stderr) == 0 {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(exit.Stderr)), "\n")
	return ": " + strings.Join(lines[max(0, len(lines)-runnerStderrLines):], "\n")
}

// runnerStderrLines is how much of the runner's stderr a failure reports.
const runnerStderrLines = 20

// dockerPath is the docker binary, as one absolute path resolved at the start
// of a run rather than as a name looked up again on each of the dozen calls a
// run makes over a twenty-minute boot.
type dockerPath string

// lookUpDocker resolves the binary once, and is the only place in this command
// that reads PATH.
func lookUpDocker() (dockerPath, error) {
	resolved, err := exec.LookPath("docker")
	if err != nil {
		return "", err
	}
	return dockerPath(resolved), nil
}

// command builds one docker invocation. Every call here goes through it, so
// the program a run executes is the one PATH named when the run began and
// cannot be swapped underneath it by a directory earlier on that list.
func (d dockerPath) command(ctx context.Context, args ...string) *exec.Cmd {
	// #nosec G204 G702 -- the program is the absolute path LookPath resolved,
	// and every argument is this command's own: a fixed container name, a temp
	// file it just created, and fixed docker subcommands. The one value a
	// caller supplies is the image, which is what -image is for.
	//
	// G702 is the same fact seen by taint analysis: -image really does reach
	// an argument here, and it always did. It became visible when the flags
	// moved onto a flag set runMain is handed, because the path from os.Args
	// is one gosec can follow and the path from a package-level flag.String
	// was not. There is nothing to escape: the person who passes -image is the
	// person running the command, and docker is exec'd with an argument
	// vector, so an image name carrying a space or a semicolon is one argument
	// docker then refuses.
	return exec.CommandContext(ctx, string(d), args...)
}

// bootTimeout bounds the wait for Rails. A first boot pulls three gigabytes
// and reconfigures; a second is under a minute.
//
// A variable rather than a constant so a test can reach the expiry, which is
// the one branch here that says something a maintainer will read at three in
// the morning: the container is up and the application is not answering. The
// test that moves it puts it back.
//
// Parsed rather than multiplied: a package-level initializer sits outside
// every block a coverage profile records, so the mutation run reports any
// operator in it as not covered, although the test of the shipped defaults
// reads the value.
var bootTimeout = cmdutil.Must(time.ParseDuration("20m"))

// pollInterval is how long the wait sleeps between attempts, for the same
// reason and with the same shape.
var pollInterval = cmdutil.Must(time.ParseDuration("10s"))

// waitForRails polls until gitlab-rails runner answers, which is a stricter
// readiness than the container's own health check: the health check passes
// once the web server answers, and this needs the application loaded.
func waitForRails(ctx context.Context, docker dockerPath) error {
	deadline := time.Now().Add(bootTimeout)
	for time.Now().Before(deadline) {
		if out, err := docker.command(ctx, "exec", containerName, "gitlab-rails", "runner", readyProbe).Output(); err == nil &&
			strings.TrimSpace(string(out)) == readyAnswer {
			return nil
		}
		// Before asking whether the container is up, because that question is
		// asked through docker with this same context: once it is cancelled
		// the inspect fails too, and a run somebody interrupted would be
		// reported as a container that died, which sends a reader to the logs
		// of a container that is fine.
		if ctx.Err() != nil {
			return fmt.Errorf("waiting for the application: %w", ctx.Err())
		}
		if !running(ctx, docker) {
			// And again on this side of it, for the same reason: the check
			// above closes the window before the inspect, not the one during
			// it. running() asks docker through this same context, so a
			// cancellation landing while that call is in flight fails it and
			// is indistinguishable here from a container that died. Asking
			// once, before, left a race that only showed up where process
			// spawning is slow enough to lose to a short deadline.
			if ctx.Err() != nil {
				return fmt.Errorf("waiting for the application: %w", ctx.Err())
			}
			out, _ := docker.command(ctx, "logs", "--tail", "20", containerName).CombinedOutput()
			return fmt.Errorf("the container stopped before the application was ready:\n%s", strings.TrimSpace(string(out)))
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for the application: %w", ctx.Err())
		case <-time.After(pollInterval):
		}
	}
	return fmt.Errorf("the application was not ready within %s: the container is up but gitlab-rails runner does not answer", bootTimeout)
}

// readyProbe is what the wait asks the container, and readyAnswer is the only
// answer that ends it.
//
// It asks a question of the database on purpose. The probe used to be
// `puts 1`, which only proves the environment loaded, and the environment can
// load against a database whose migrations have not run: a boot that never
// reaches a table cannot notice the table is missing. The introspection does
// reach one, so it failed with `relation "application_settings" does not
// exist` on a container this wait had already called ready, twice, each time
// after a five-minute boot. Asking for a table the application always has
// makes the wait cover the same ground the run afterwards will.
const (
	readyProbe  = `puts(ApplicationSetting.table_exists? ? "ready" : "migrating")`
	readyAnswer = "ready"
)

// running reports whether the container is still up, so a boot that died is
// reported with its logs rather than waited out.
func running(ctx context.Context, docker dockerPath) bool {
	out, err := docker.command(ctx, "inspect", "-f", "{{.State.Running}}", containerName).Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

// imageDigest is the image's repository digest, which is what makes a
// regeneration reproducible: a tag moves and a digest does not. An image
// pulled without one reports none rather than failing the run.
func imageDigest(ctx context.Context, docker dockerPath, image string) string {
	out, err := docker.command(ctx, "inspect", "-f", "{{index .RepoDigests 0}}", image).Output()
	if err != nil {
		return ""
	}
	digest := strings.TrimSpace(string(out))
	if _, after, found := strings.Cut(digest, "@"); found {
		return after
	}
	return ""
}
