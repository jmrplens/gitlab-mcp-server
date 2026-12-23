// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// stamp_test.go holds the stamp subcommand to what
// scripts/update-server-json-sha.sh did, and homebrew_test.go holds the
// homebrew subcommand to scripts/update-homebrew-tap.sh.
//
// testdata/release_stamp.json is the record of both, taken at the tip of the
// layer below this one with jq 1.6. Each stamp run laid out a scratch tree
// holding the six manifests the stamp writes (frozen in the record as
// inputs), changed as the run says (the edited manifests are recorded, not
// the edit), a dist/ with a checksums.txt and stand-in .mcpb bundles, ran the
// script there with RELEASE_PACKAGES naming a build of this command for the
// npm step, and kept the exit status, stdout, stderr and every manifest the
// run changed, as the lines that differ from the input or as the whole text.
//
// Two differences are held on purpose. The note the npm step prints when
// the launcher's package.json is absent names the file alone: the script
// also skipped the step when RELEASE_PACKAGES was unset, and this command is
// what the step called. And checksums.txt is read through
// cmd/internal/releaseassets, as every reader of it in this repository is,
// rather than as the shell's read split it: a line that is not a digest, two
// spaces and a name, and a name listed twice, are refused with the line named
// before any manifest is written, and a last line with no newline is read.
// stampDifferences declares the recorded run that differs for it, and
// stampChecksumVariants the files the record holds none of where the two
// readers part.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// stampRecord is testdata/release_stamp.json.
type stampRecord struct {
	RecordedFrom string                  `json:"recorded_from"`
	Version      string                  `json:"version"`
	Inputs       map[string]string       `json:"inputs"`
	Outputs      map[string]recordedText `json:"outputs"`
	License      string                  `json:"license"`
	GitEnv       map[string]string       `json:"git_env"`
	Stamps       []stampRun              `json:"stamps"`
	Taps         []tapRun                `json:"taps"`
}

// recordedText is a file's text: whole, or as the lines that differ from
// the input named by From, by index.
type recordedText struct {
	From  string            `json:"from"`
	Lines map[string]string `json:"lines"`
	Text  *string           `json:"text"`
}

// stampRun is one recorded run of update-server-json-sha.sh.
type stampRun struct {
	Name    string                  `json:"name"`
	Args    []string                `json:"args"`
	Files   map[string]string       `json:"files"`
	Remove  []string                `json:"remove"`
	Edited  map[string]recordedText `json:"edited"`
	Exit    int                     `json:"exit"`
	Stdout  string                  `json:"stdout"`
	Stderr  string                  `json:"stderr"`
	Changed map[string]string       `json:"changed"`
}

// readStampRecord loads the record.
func readStampRecord(t *testing.T) stampRecord {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "release_stamp.json"))
	if err != nil {
		t.Fatalf("read the record: %v", err)
	}
	var record stampRecord
	if err = json.Unmarshal(data, &record); err != nil {
		t.Fatalf("decode the record: %v", err)
	}
	if len(record.Stamps) == 0 || len(record.Taps) == 0 {
		t.Fatal("the record holds no runs")
	}
	return record
}

// resolve is a recorded text as the file's content: whole, or the input it
// names with the recorded lines replaced.
func (r stampRecord) resolve(t *testing.T, text recordedText, path string) string {
	t.Helper()
	if text.Text != nil {
		return *text.Text
	}
	from := text.From
	if from == "" {
		from = path
	}
	lines := strings.Split(r.Inputs[from], "\n")
	for index, line := range text.Lines {
		i, err := strconv.Atoi(index)
		if err != nil || i >= len(lines) {
			t.Fatalf("recorded line %q of %s is outside the input", index, from)
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// writeTree writes files under root, making their directories.
func writeTree(t *testing.T, root string, files map[string][]byte) {
	t.Helper()
	for name, data := range files {
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// layOutStampTree builds the scratch tree one recorded run started from and
// returns it with the manifests it holds.
func layOutStampTree(t *testing.T, record stampRecord, run stampRun) (string, map[string]string) {
	t.Helper()
	root := t.TempDir()
	manifests := maps.Clone(record.Inputs)
	for _, path := range run.Remove {
		delete(manifests, path)
	}
	for path, text := range run.Edited {
		manifests[path] = record.resolve(t, text, path)
	}
	files := map[string][]byte{}
	for path, text := range manifests {
		files[path] = []byte(text)
	}
	for path, content := range run.Files {
		if strings.HasSuffix(path, ".txt") {
			files[path] = []byte(content)
			continue
		}
		data, err := base64.StdEncoding.DecodeString(content)
		if err != nil {
			t.Fatalf("recorded file %s is not base64: %v", path, err)
		}
		files[path] = data
	}
	writeTree(t, root, files)
	return root, manifests
}

// checksumsPlaceholder stands, in a declared stderr, for the path of the
// run's checksums file, which lies under the test's own scratch tree.
const checksumsPlaceholder = "<checksums>"

// recordedNoticesDigest is the digest the record's checksums files give
// THIRD_PARTY_NOTICES, on their first line.
const recordedNoticesDigest = "3e1b4e657cd56b183bdfa5ea10c3e1770f17540ae0e307b2b163a1f73050aa8d"

// stampDifference is how a run the command is not held to repeating ends
// instead: refused with this exit status and stderr before any manifest is
// written, so with nothing on stdout and every manifest as it started.
type stampDifference struct {
	exit   int
	stderr string
}

// checksumsRefusal is the stderr of a run that ends on a line of the
// checksums file that is not a digest, two spaces and a name, as
// cmd/internal/releaseassets names it.
func checksumsRefusal(line int, text string) string {
	return fmt.Sprintf("ERROR: %s:%d: %q is not a SHA-256 and a file name separated by two spaces\n", checksumsPlaceholder, line, text)
}

// stampDifferences are the recorded runs whose outcome the command is not
// held to repeating, by name, each with how it ends instead.
var stampDifferences = map[string]stampDifference{
	// The file opens with a blank line and ends with a word alone and a
	// blank line, which the shell's read skipped; the shared parser refuses
	// the file at the first.
	"a checksums file with blank and odd lines": {1, checksumsRefusal(1, "")},
}

// stampChecksumVariants are checksums files the record holds none of, where
// the shell's read and the shared parser part. Each is the recorded run
// named by from with its checksums.txt rewritten, and is held to refused
// or, with none declared, to the recorded run, which is what the script did
// with the file as GoReleaser writes it.
var stampChecksumVariants = []struct {
	name, from string
	rewrite    func(string) string
	refused    *stampDifference
}{
	{
		// The script's read never reached a last line with no newline, so
		// the binary that line named got no hash and the run ended on "no
		// package got a hash"; the parser reads the line.
		name: "a last line with no newline", from: "binaries named by the identifiers",
		rewrite: func(sums string) string { return lastWithoutNewline(sums, "gitlab-mcp-server-linux-amd64") },
	},
	{
		// The script read both lines and set the hash twice, printing the
		// name twice; which digest is the release's is not certain.
		name: "a name listed twice", from: "a release with its bundles and digest",
		rewrite: func(sums string) string { return sums + recordedNoticesDigest + "  " + noticesName + "\n" },
		refused: &stampDifference{1, "ERROR: " + checksumsPlaceholder + ":8: " + noticesName + " is listed twice\n"},
	},
	{
		// The shell's read split on any blank, so a tab or one space read
		// as two spaces did; GoReleaser writes two spaces and nothing else.
		name: "a tab between digest and name", from: "a release with its bundles and digest",
		rewrite: func(sums string) string { return strings.ReplaceAll(sums, "  ", "\t") },
		refused: &stampDifference{1, checksumsRefusal(1, recordedNoticesDigest+"\t"+noticesName)},
	},
	{
		name: "one space between digest and name", from: "a release with its bundles and digest",
		rewrite: func(sums string) string { return strings.ReplaceAll(sums, "  ", " ") },
		refused: &stampDifference{1, checksumsRefusal(1, recordedNoticesDigest+" "+noticesName)},
	},
}

// lastWithoutNewline is sums with the line naming name moved to the end and
// the file's last newline removed.
func lastWithoutNewline(sums, name string) string {
	var kept, moved []string
	for line := range strings.SplitSeq(strings.TrimSuffix(sums, "\n"), "\n") {
		if strings.HasSuffix(line, "  "+name) {
			moved = append(moved, line)
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(append(kept, moved...), "\n")
}

// TestStamp_RecordedRuns_MatchTheScript replays every recorded stamp run and
// holds the exit code, stdout, stderr and every manifest to the script's,
// or to the outcome stampDifferences declares instead, and checks that
// nothing else under the manifests moved. A declaration that names no
// recorded run fails, since it excuses nothing.
func TestStamp_RecordedRuns_MatchTheScript(t *testing.T) {
	record := readStampRecord(t)
	recorded := map[string]bool{}
	for _, run := range record.Stamps {
		recorded[run.Name] = true
		t.Run(run.Name, func(t *testing.T) {
			var refused *stampDifference
			if difference, declared := stampDifferences[run.Name]; declared {
				refused = &difference
			}
			replayStampRun(t, record, run, refused)
		})
	}
	for _, name := range slices.Sorted(maps.Keys(stampDifferences)) {
		if !recorded[name] {
			t.Errorf("stampDifferences declares %q, which names no recorded run", name)
		}
	}
}

// TestStamp_ChecksumsTheScriptReadOtherwise_FollowTheSharedParser replays
// each of stampChecksumVariants: a recorded run whose checksums.txt is one
// the shell's read and cmd/internal/releaseassets read differently.
func TestStamp_ChecksumsTheScriptReadOtherwise_FollowTheSharedParser(t *testing.T) {
	record := readStampRecord(t)
	runs := map[string]stampRun{}
	for _, run := range record.Stamps {
		runs[run.Name] = run
	}
	for _, variant := range stampChecksumVariants {
		t.Run(variant.name, func(t *testing.T) {
			run, found := runs[variant.from]
			if !found {
				t.Fatalf("no recorded run is named %q", variant.from)
			}
			run.Files = maps.Clone(run.Files)
			run.Files["dist/checksums.txt"] = variant.rewrite(run.Files["dist/checksums.txt"])
			replayStampRun(t, record, run, variant.refused)
		})
	}
}

// replayStampRun runs one recorded stamp run again over the tree it started
// from and holds it to the script's outcome, or, given refused, to that
// refusal with nothing printed and nothing written.
func replayStampRun(t *testing.T, record stampRecord, run stampRun, refused *stampDifference) {
	t.Helper()
	root, before := layOutStampTree(t, record, run)
	var stdout, stderr bytes.Buffer
	code := runIn(root, append([]string{"stamp"}, run.Args...), &stdout, &stderr, os.Getenv)
	// The npm note names the file alone, a difference every run holds.
	wantExit, wantStderr := run.Exit, run.Stderr
	wantOut := strings.ReplaceAll(run.Stdout, " not found or RELEASE_PACKAGES not set, skipping", " not found, skipping")
	if refused != nil {
		wantExit, wantOut = refused.exit, ""
		wantStderr = strings.ReplaceAll(refused.stderr, checksumsPlaceholder, localPath(root, run.Args[0]))
		run.Changed = nil
	}
	if code != wantExit {
		t.Errorf("exit %d, want %d (stderr %q)", code, wantExit, stderr.String())
	}
	if stdout.String() != wantOut {
		t.Errorf("stdout differs:\n--- got\n%s\n--- want\n%s", stdout.String(), wantOut)
	}
	if stderr.String() != wantStderr {
		t.Errorf("stderr differs:\n--- got\n%s\n--- want\n%s", stderr.String(), wantStderr)
	}
	compareStampedManifests(t, record, run, root, before)
}

// compareStampedManifests holds every manifest a run started from to what
// the script left, and the tree to holding no temporary file.
func compareStampedManifests(t *testing.T, record stampRecord, run stampRun, root string, before map[string]string) {
	t.Helper()
	for _, path := range slices.Sorted(maps.Keys(before)) {
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		want := before[path]
		if hash, changed := run.Changed[path]; changed {
			want = record.resolve(t, record.Outputs[hash], path)
		}
		if string(got) != want {
			t.Errorf("%s differs from what the script left:\n--- got\n%s\n--- want\n%s", path, got, want)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "tmp.") {
			t.Errorf("the run left %s behind", entry.Name())
		}
	}
}

// TestStamp_SecondRunWithTheSameInputs_WritesTheSameFiles holds the stamp to
// what commit-manifests relies on: run again over its own result with the
// same arguments, it writes the same bytes.
func TestStamp_SecondRunWithTheSameInputs_WritesTheSameFiles(t *testing.T) {
	record := readStampRecord(t)
	run := record.Stamps[0]
	root, before := layOutStampTree(t, record, run)
	snapshot := func() map[string]string {
		files := map[string]string{}
		for path := range before {
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
			if err != nil {
				t.Fatal(err)
			}
			files[path] = string(data)
		}
		return files
	}
	var out bytes.Buffer
	if code := runIn(root, append([]string{"stamp"}, run.Args...), &out, &out, os.Getenv); code != 0 {
		t.Fatalf("first run exited %d: %s", code, out.String())
	}
	first := snapshot()
	if code := runIn(root, append([]string{"stamp"}, run.Args...), &out, &out, os.Getenv); code != 0 {
		t.Fatalf("second run exited %d: %s", code, out.String())
	}
	for path, text := range snapshot() {
		if text != first[path] {
			t.Errorf("%s moved on the second run", path)
		}
	}
}

// TestStamp_Manifests_AreReplacedNotRewrittenInPlace holds the stamp to the
// script's jq > tmp && mv: each manifest is written whole to a new file that
// then takes its name, so a write that fails part way, a full disk for one,
// leaves the manifest it was replacing intact. A hard link taken before the
// run tells the two apart: a replaced manifest leaves the link on the old
// bytes, and one rewritten in place moves the link with it.
func TestStamp_Manifests_AreReplacedNotRewrittenInPlace(t *testing.T) {
	record := readStampRecord(t)
	run := record.Stamps[0]
	root, before := layOutStampTree(t, record, run)
	links := t.TempDir()
	written := []string{stampServerJSON}
	for _, manifest := range stampManifests {
		written = append(written, manifest[0])
	}
	held := map[string]string{}
	for _, path := range written {
		if _, changed := run.Changed[path]; !changed {
			continue
		}
		link := filepath.Join(links, strings.ReplaceAll(path, "/", "_"))
		if err := os.Link(filepath.Join(root, filepath.FromSlash(path)), link); err != nil {
			t.Skipf("this filesystem takes no hard link: %v", err)
		}
		held[path] = link
	}
	if len(held) == 0 {
		t.Fatal("the recorded run changes none of the manifests the stamp writes")
	}
	var out bytes.Buffer
	if code := runIn(root, append([]string{"stamp"}, run.Args...), &out, &out, os.Getenv); code != run.Exit {
		t.Fatalf("exit %d, the script exited %d: %s", code, run.Exit, out.String())
	}
	for _, path := range slices.Sorted(maps.Keys(held)) {
		got, err := os.ReadFile(held[path])
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != before[path] {
			t.Errorf("%s was rewritten in place: a link to the file it replaced moved with it", path)
		}
	}
}

// TestStamp_ABundleItCannotRead_IsNamedOnStderr verifies that a bundle that
// is there but cannot be read ends the run with the read error on stderr,
// naming the bundle, rather than an exit code with nothing said.
func TestStamp_ABundleItCannotRead_IsNamedOnStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps no POSIX read permission to take away")
	}
	if os.Geteuid() == 0 {
		t.Skip("root reads a file with no permissions on it, so the read cannot be made to fail")
	}
	record := readStampRecord(t)
	run := record.Stamps[0]
	root, _ := layOutStampTree(t, record, run)
	bundle := filepath.Join("dist", "unreadable.mcpb")
	writeTree(t, root, map[string][]byte{bundle: []byte("PK")})
	if err := os.Chmod(filepath.Join(root, bundle), 0); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := runIn(root, []string{"stamp", run.Args[0], run.Args[1], filepath.ToSlash(bundle)}, &stdout, &stderr, os.Getenv)
	if code != 1 || !strings.Contains(stderr.String(), "ERROR: ") || !strings.Contains(stderr.String(), "unreadable.mcpb") {
		t.Errorf("exit %d, stderr %q; want 1 and an ERROR line naming the bundle", code, stderr.String())
	}
}

// TestStamp_AManifestThatIsNotAnObject_IsRefusedNotReported verifies that a
// manifest holding valid JSON other than an object ends the run on an ERROR
// line naming it and is left as it was. It has no member to set, so stamping
// it would change nothing and report the version as set.
func TestStamp_AManifestThatIsNotAnObject_IsRefusedNotReported(t *testing.T) {
	t.Parallel()

	record := readStampRecord(t)
	run := record.Stamps[0]
	for _, path := range []string{stampServerJSON, "plugin.json", "mcpb/manifest.json", npmMainDir + "/" + npmManifest} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			root, _ := layOutStampTree(t, record, run)
			writeTree(t, root, map[string][]byte{path: []byte("[]\n")})
			var stdout, stderr bytes.Buffer
			code := runIn(root, append([]string{"stamp"}, run.Args...), &stdout, &stderr, noEnv)
			if want := "ERROR: " + path + " is not a JSON object\n"; code != 1 || stderr.String() != want {
				t.Errorf("exit %d, stderr %q; want 1 and %q", code, stderr.String(), want)
			}
			if strings.Contains(stdout.String(), "\n"+path+" version set to") {
				t.Errorf("stdout reports %s stamped:\n%s", path, stdout.String())
			}
			if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path))); err != nil || string(data) != "[]\n" {
				t.Errorf("%s holds %q (%v), want it as it was", path, data, err)
			}
		})
	}
}

// TestStamp_RefusesACommandLineItCannotUse holds the argument count to the
// script's: two to four positionals, and a usage error otherwise.
func TestStamp_RefusesACommandLineItCannotUse(t *testing.T) {
	for _, args := range [][]string{{"dist/checksums.txt"}, {"a", "b", "c", "d", "e"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := runIn(t.TempDir(), append([]string{"stamp"}, args...), &stdout, &stderr, os.Getenv); code != 2 || !strings.Contains(stderr.String(), "stamp takes") {
				t.Errorf("exit %d, stderr %q", code, stderr.String())
			}
		})
	}
}
