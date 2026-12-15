// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/graphqldocs"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/graphqlintrospect"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/provenance"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cmdutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/graphqlschema"
)

// prefix names this command on every line it writes, so a failure in a
// composite make target says which of them produced it.
const prefix = "audit_graphql_documents:"

// auditPatterns are the packages the audit loads. Every GraphQL document this
// server sends lives under them.
var auditPatterns = []string{"./internal/..."}

// auditRun is one configured run: where to look, what to look at, what to judge
// it against, and how much to say about what passed.
type auditRun struct {
	dir      string
	verbose  bool
	patterns []string
	// live names a GraphQL endpoint to introspect right now and judge the
	// documents against, instead of the pinned schema. It is the one check the
	// pin cannot perform: the pin says our documents were valid on gitlab.com
	// on the day it was taken, this says they are valid on the GitLab that
	// shipped today, which is the version a self-managed instance runs.
	live string
	// schemaPath names an SDL file to judge the documents against instead of
	// the pinned one, for a schema already on disk: one captured earlier, or
	// one belonging to the particular self-managed release a document is meant
	// for.
	schemaPath string
	// token is sent to the instance named by live. GitLab answers introspection
	// to anyone, so this only decides whether the report can name the version
	// that answered, which GitLab refuses to tell an anonymous caller. It is
	// resolved by [graphqlintrospect.CredentialFor], so it is empty unless the
	// endpoint is the instance GITLAB_URL names.
	token string
	// tokenWithheld says why a token that exists was not sent, so a report
	// naming an unknown version says which of the two reasons it is: an
	// instance that would not answer, or a credential this run declined to
	// hand it.
	tokenWithheld string
	// now supplies the day the pin's age is measured from, as a parameter so a
	// test can assert on the drift report it produced.
	now func() time.Time
	// release puts the documents, this repository's and client-go's, through
	// the release pin as well, on a run that judges by the gitlab.com pin. It
	// is what `make check-graphql-documents` gates on beside the pin, and a
	// field rather than a constant so a test of the pinned run over a fixture
	// module, which requires no client-go, can leave it out.
	release bool
}

// exitProcess ends the process with the status main was handed. It is a
// variable so a test can run main in its own process and read that status.
var exitProcess = os.Exit

func main() {
	exitProcess(runMain(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

// runMain is main with its command line, its environment and its streams
// handed to it, and its exit status returned: 2 for a command line that does
// not parse, 0 for a request for help, and otherwise what [run] decides.
func runMain(args []string, getenv func(string) string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("audit_graphql_documents", flag.ContinueOnError)
	flags.SetOutput(errOut)
	dir := flags.String("dir", ".", "repository root to audit")
	verbose := flags.Bool("v", false, "list every document checked, not only the refused ones")
	schemaPath := flags.String("schema", "", "SDL file to judge the documents against, instead of the pinned schema")
	live := flags.String("live", "", "GraphQL endpoint to introspect now and judge the documents against, instead of the pinned schema")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	credential, withheld := graphqlintrospect.CredentialFor(*live, getenv("GITLAB_URL"), getenv("GITLAB_TOKEN"))
	return run(auditRun{
		dir:           *dir,
		verbose:       *verbose,
		patterns:      auditPatterns,
		live:          *live,
		schemaPath:    *schemaPath,
		token:         credential,
		tokenWithheld: withheld,
		release:       true,
	}, out, errOut)
}

// run is main with its streams and its exit status handed to it, so the ways
// this audit ends are reachable from a test instead of only from a process. It
// returns the exit status rather than calling os.Exit.
func run(cfg auditRun, out, errOut io.Writer) int {
	probed, judgedBy, err := resolveSchema(cfg)
	if err != nil {
		fmt.Fprintln(errOut, prefix, err)
		return 1
	}

	result, err := graphqldocs.Audit(graphqldocs.Options{
		Dir:        cfg.dir,
		Patterns:   cfg.patterns,
		Schema:     probed,
		Provenance: judgedBy,
	})
	if err != nil {
		fmt.Fprintln(errOut, prefix, err)
		return 1
	}

	roots := trimRoots(cfg.dir)

	if cfg.verbose {
		refused := refusedDocuments(result)
		for _, found := range result.Documents {
			if !refused[found.Position] {
				fmt.Fprintf(out, "    ok  %s %s\n", found.Package, found.Label())
			}
		}
	}
	for _, refusal := range result.Refusals {
		fmt.Fprint(errOut, finding(roots, refusal))
	}

	// Drift is reported whether or not a document was refused, and it is not
	// itself a failure. A refusal says a document broke; the drift under our
	// selection sets says how far the pin has moved from what an instance
	// serves now, which is the question a reader of that refusal asks next.
	if probed != nil {
		// The pinned schema and its provenance record are embedded, and their
		// own gate (make check-graphql-schema) refuses a build where either
		// does not load, so a failure here is not something this command could
		// act on.
		var sdk sdkRead
		sdk.documents, sdk.err = readSDKDocuments(cfg.dir)
		fmt.Fprint(out, driftReport(
			cmdutil.Must(graphqlschema.Schema()), probed, result.Documents, sdk,
			cmdutil.Must(graphqlschema.SourceInfo()), provenance.Clock(cfg.now),
		))
	}

	status := 0
	if len(result.Refusals) > 0 {
		fmt.Fprintf(errOut, "\n%s the schema refuses %d of %d document(s) (%s)\n",
			prefix, len(result.Refusals), len(result.Documents), result.Provenance)
		status = 1
	} else {
		fmt.Fprintf(out, "%s %d document(s) accepted (%s)\n", prefix, len(result.Documents), result.Provenance)
	}

	// The release is asked only of a run that judged by the gitlab.com pin. A
	// run handed a schema of its own is asking about that schema, and is
	// already the comparison the release pass makes, against another one.
	if cfg.release && probed == nil && releaseFails(cfg.dir, result.Documents, roots, out, errOut) {
		status = 1
	}
	return status
}

// releasePin returns the release schema and its record. It is a variable so a
// test can hand the release pass a schema of its own; the default reads the
// embedded pin, whose own gate (make check-graphql-schema) refuses a build
// where either file does not load, so a failure there is not something this
// command could act on.
var releasePin = func() (*ast.Schema, graphqlschema.ReleaseSource) {
	return cmdutil.Must(graphqlschema.ReleaseSchema()), cmdutil.Must(graphqlschema.ReleaseSourceInfo())
}

// releaseFails runs the release pass over the documents the pinned run read
// and the ones client-go builds, reports it, and says whether it fails the run.
func releaseFails(dir string, documents []graphqldocs.Document, roots []string, out, errOut io.Writer) bool {
	schema, source := releasePin()
	var sdk sdkRead
	sdk.documents, sdk.err = readSDKDocuments(dir)
	verdict := judgeRelease(schema, documents, sdk, releaseTable())
	reportRelease(verdict, source, roots, out, errOut)
	return verdict.failed()
}

// releaseTable returns the declarations the release pass sorts refusals by.
// It is a variable so a test that hands the pass client-go documents of its
// own can hand it the declarations that go with them, since an entry of the
// real table answers a real client-go document and is stale against any
// other set.
var releaseTable = releaseDeclarations

// readSDKDocuments reads the documents client-go builds, for the drift report
// of a run that compares two schemas. It is a variable so a test can hand the
// report documents of its own instead of loading a module.
var readSDKDocuments = readClientGoDocuments

// readClientGoDocuments reads the documents of the client-go the module in dir
// requires, every shell the collector can render rendered.
//
// Only the drift report reads them, and never this command's gate: a document
// client-go builds that a schema refuses is fixed upstream rather than here,
// which is why R-PATH reports those refusals and this command does not judge
// them. What the drift report asks of them is the question a re-pin needs
// answered of every document that reaches GitLab through this server: what the
// two schemas disagree about under it.
func readClientGoDocuments(dir string) ([]graphqldocs.Document, error) {
	sdkDir, err := graphqldocs.SDKDirectory(dir)
	if err != nil {
		return nil, err
	}
	return graphqldocs.SDKDocuments(sdkDir)
}

// resolveSchema decides what this run judges by, and returns nil when that is
// the pin. A non-nil schema is one the caller handed the audit rather than one
// it loaded itself, which is also exactly the condition drift can be reported
// under: there are two schemas to compare only when somebody supplied the
// second.
//
// Written as a chain of returns rather than a tagless switch, whose case
// expressions carry no statement counter for the mutation gate to see.
func resolveSchema(cfg auditRun) (*ast.Schema, string, error) {
	if cfg.live != "" && cfg.schemaPath != "" {
		return nil, "", errors.New("-live and -schema both name a schema to judge by: pass one")
	}
	if cfg.live != "" {
		ctx, cancel := context.WithTimeout(context.Background(), graphqlintrospect.FetchTimeout)
		defer cancel()
		return liveSchema(ctx, cfg.live, cfg.token, cfg.tokenWithheld)
	}
	if cfg.schemaPath == "" {
		return nil, "", nil
	}
	sdl, err := os.ReadFile(cfg.schemaPath) //#nosec G304 -- the path is the operator's own -schema flag
	if err != nil {
		return nil, "", fmt.Errorf("read the schema to judge against: %w", err)
	}
	schema, err := graphqlschema.Load(sdl)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", cfg.schemaPath, err)
	}
	return schema, fmt.Sprintf("%d types from %s, not the pinned schema", len(schema.Types), cfg.schemaPath), nil
}

// refusedDocuments indexes the refusals by position so the verbose listing can
// name what passed without repeating what failed. The position is the key
// because it is what tells two documents apart: an inline one has no name, and
// a package holds several.
func refusedDocuments(result graphqldocs.Result) map[token.Position]bool {
	refused := make(map[token.Position]bool, len(result.Refusals))
	for _, refusal := range result.Refusals {
		refused[refusal.Document.Position] = true
	}
	return refused
}

// finding renders one refused document with every reason under it.
func finding(roots []string, refusal graphqldocs.Refusal) string {
	var report strings.Builder
	fmt.Fprintf(&report, "%s %s (%s)\n",
		refusal.Document.Package, refusal.Document.Label(), relative(refusal.Document.Position, roots))
	for _, reason := range refusal.Reasons {
		fmt.Fprintf(&report, "    - %s\n", reason)
	}
	return report.String()
}

// trimRoots returns every spelling of -dir a position might be trimmed
// against, most specific first.
//
// Positions come out of the loader absolute, so the root has to be absolute
// too, whatever the flag was written as. One spelling is not enough, and the
// two platforms that prove it disagree about which one is right. On macOS the
// loader resolves symlinks while os.Getwd answers with the logical path when
// PWD names the same directory, so the root reads /var/folders/... and the
// finding /private/var/folders/...; resolving the root fixes that. On Windows
// the runner's temp directory is reached through the 8.3 short name
// RUNNER~1 and EvalSymlinks rewrites it to the long one, which is the same
// failure the other way round. So both are offered and the first that trims
// wins, rather than one being guessed at.
func trimRoots(dir string) []string {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return []string{dir}
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil || resolved == absolute {
		return []string{absolute}
	}

	return []string{resolved, absolute}
}

// relative trims a position to the repository root so a finding reads as a
// path a person can open. The first root that contains it wins; a position
// under none of them is named in full.
func relative(position token.Position, roots []string) string {
	for _, root := range roots {
		if root == "" {
			continue
		}
		if trimmed, err := filepath.Rel(root, position.Filename); err == nil && !strings.HasPrefix(trimmed, "..") {
			return fmt.Sprintf("%s:%d", filepath.ToSlash(trimmed), position.Line)
		}
	}

	return fmt.Sprintf("%s:%d", position.Filename, position.Line)
}
