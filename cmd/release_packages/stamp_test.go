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
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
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
// naming the bundle, rather than an exit code with nothing said, and before
// any manifest is written. The read is stood in for, since a root test run
// reads a file whatever its permissions and Windows has none to take away.
func TestStamp_ABundleItCannotRead_IsNamedOnStderr(t *testing.T) {
	t.Parallel()

	record := readStampRecord(t)
	run := record.Stamps[0]
	root, _ := layOutStampTree(t, record, run)
	writeTree(t, root, map[string][]byte{"dist/unreadable.mcpb": []byte("PK")})
	before := snapshotTree(t, root)
	var stdout, stderr bytes.Buffer
	s := newStamp(root, run.Args[1], "", &stdout, &stderr)
	var asked string
	s.readBundle = func(file string) ([]byte, error) {
		asked = file
		return nil, os.ErrPermission
	}
	code := s.run(run.Args[0], "dist/unreadable.mcpb")
	if want := "ERROR: mcpb bundle dist/unreadable.mcpb cannot be read: permission denied\n"; code != 1 || stderr.String() != want || stdout.Len() != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q; want 1, nothing and %q", code, stdout.String(), stderr.String(), want)
	}
	if want := filepath.Join(root, "dist", "unreadable.mcpb"); asked != want {
		t.Errorf("the run read %q, want %q", asked, want)
	}
	if after := snapshotTree(t, root); !maps.EqualFunc(before, after, sameTreeFile) {
		t.Error("a refused bundle still changed the tree")
	}
}

// TestStamp_AManifestThatCannotBeWritten_EndsTheRunThere verifies that a
// write that fails, a disk that fills part way through a run, ends the stamp
// at that manifest with the reason on stderr: nothing after it is written or
// reported, and the npm launcher keeps its version. server.json is written
// four times, once a step, and each manifest beside it once.
func TestStamp_AManifestThatCannotBeWritten_EndsTheRunThere(t *testing.T) {
	t.Parallel()

	record := readStampRecord(t)
	run := record.Stamps[0]
	for _, tc := range []struct {
		name            string
		failAt          int
		said, neverSaid string
	}{
		{name: "the versions of server.json", failAt: 1, said: "Per-package version fields set to", neverSaid: "Identifiers pinned to"},
		{name: "the hashes of server.json", failAt: 4, said: "OCI image reference pinned to", neverSaid: "Updated "},
		{name: "a manifest beside it", failAt: 5, said: "Updated ", neverSaid: stampManifests[0][0] + " version set to"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root, before := layOutStampTree(t, record, run)
			var stdout, stderr bytes.Buffer
			s := newStamp(root, run.Args[1], optional(run.Args, 3, ""), &stdout, &stderr)
			writes := 0
			s.replace = func(file string, data []byte) error {
				if writes++; writes == tc.failAt {
					return errDiskFull
				}
				return replaceFile(file, data)
			}
			code := s.run(run.Args[0], optional(run.Args, 2, ""))
			if code != 1 || stderr.String() != "ERROR: the disk is full\n" || writes != tc.failAt {
				t.Errorf("exit %d, stderr %q, %d writes; want 1, the reason and %d", code, stderr.String(), writes, tc.failAt)
			}
			if !strings.Contains(stdout.String(), tc.said) || strings.Contains(stdout.String(), tc.neverSaid) {
				t.Errorf("stdout names %q or lacks %q:\n%s", tc.neverSaid, tc.said, stdout.String())
			}
			launcher := npmMainDir + "/" + npmManifest
			if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(launcher))); err != nil || string(data) != before[launcher] {
				t.Errorf("the npm launcher moved in a run that never reached it (%v)", err)
			}
		})
	}
}

// TestStamp_AManifestItCannotRead_IsNamed covers a manifest that is not
// JSON, met in the run, and one that is gone by the time it is read.
func TestStamp_AManifestItCannotRead_IsNamed(t *testing.T) {
	t.Parallel()

	record := readStampRecord(t)
	run := record.Stamps[0]
	for _, path := range []string{stampServerJSON, "lhm.plugin.json"} {
		t.Run(path+" malformed", func(t *testing.T) {
			t.Parallel()

			root, _ := layOutStampTree(t, record, run)
			writeTree(t, root, map[string][]byte{path: []byte("{")})
			var stdout, stderr bytes.Buffer
			code := runIn(root, append([]string{"stamp"}, run.Args...), &stdout, &stderr, noEnv)
			if want := "ERROR: " + path + " could not be read as JSON: "; code != 1 || !strings.HasPrefix(stderr.String(), want) {
				t.Errorf("exit %d, stderr %q; want 1 and %q", code, stderr.String(), want)
			}
		})
	}
	t.Run("absent", func(t *testing.T) {
		t.Parallel()

		if doc, err := readJSONFile(t.TempDir(), "plugin.json"); doc != nil || !errors.Is(err, os.ErrNotExist) {
			t.Errorf("readJSONFile = %v, %v; want the file reported absent", doc, err)
		}
	})
}

// TestReplaceFile_ATargetItCannotTake_LeavesNothingBehind covers the two ends
// of the replacement: a directory that holds no temporary file, and a name
// the finished file cannot take, after which no temporary file is left.
func TestReplaceFile_ATargetItCannotTake_LeavesNothingBehind(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := replaceFile(filepath.Join(dir, "absent", "plugin.json"), []byte("{}\n")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("replaceFile into an absent directory = %v, want it reported absent", err)
	}
	writeFile(t, dir, "plugin.json/kept", []byte("kept"))
	if err := replaceFile(filepath.Join(dir, "plugin.json"), []byte("{}\n")); err == nil {
		t.Error("replaceFile took the name of a directory")
	}
	if left := snapshotTree(t, dir); len(left) != 1 || string(left["plugin.json/kept"].data) != "kept" {
		t.Errorf("the failed replacements left %q, want the file in the directory alone", slices.Sorted(maps.Keys(left)))
	}
}

// TestReadBundles_AListEndingInAComma_ReadsTheBundlesBeforeIt verifies that
// the empty field after a trailing comma is dropped, as the shell's read
// dropped it, rather than looked up as a bundle.
func TestReadBundles_AListEndingInAComma_ReadsTheBundlesBeforeIt(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, root, "dist/one.mcpb", zipOf(t, []string{"manifest.json"}, func(*zip.FileHeader) {}))
	var stdout, stderr bytes.Buffer
	bundles, err := newStamp(root, "9.8.7", "", &stdout, &stderr).readBundles("dist/one.mcpb,")
	if err != nil || stderr.Len() != 0 {
		t.Fatalf("readBundles: %v, stderr %q", err, stderr.String())
	}
	if len(bundles) != 1 || bundles[0].name != "one.mcpb" || jsonList(bundles[0].platforms...).joinStrings(",") != "darwin" {
		t.Errorf("readBundles = %+v, want one.mcpb serving darwin", bundles)
	}
}

// TestBundlePlatforms_EachManifest_IsReadOrRefused holds what the stamp
// accepts of a bundle: the platforms its manifest.json lists, wherever in the
// archive it stands, none for a list that is absent or null, and a refusal of
// everything it cannot read a list from.
func TestBundlePlatforms_EachManifest_IsReadOrRefused(t *testing.T) {
	t.Parallel()

	bundle := func(manifest string) []byte {
		return buildZip(t, func(archive *zip.Writer) error {
			w, err := archive.Create("icon.png")
			if err = put(w, err, "icon"); err != nil {
				return err
			}
			w, err = archive.Create("manifest.json")
			return put(w, err, manifest)
		})
	}
	for _, tc := range []struct {
		name    string
		data    []byte
		want    string
		refused bool
	}{
		{name: "a list after another entry", data: bundle(`{"compatibility":{"platforms":["darwin","linux"]}}`), want: "darwin,linux"},
		{name: "no compatibility", data: bundle(`{}`)},
		{name: "a null list", data: bundle(`{"compatibility":{"platforms":null}}`)},
		{name: "a string for a list", data: bundle(`{"compatibility":{"platforms":"darwin"}}`), refused: true},
		{name: "a manifest that is not JSON", data: bundle(`{`), refused: true},
		{name: "a manifest whose bytes are corrupt", data: corruptManifest(t), refused: true},
		{name: "no manifest", data: zipOf(t, []string{"icon.png"}, func(*zip.FileHeader) {}), refused: true},
		{name: "a file that is no archive", data: []byte("PK"), refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			platforms, ok := bundlePlatforms(tc.data)
			if got := jsonList(platforms...).joinStrings(","); ok == tc.refused || got != tc.want {
				t.Errorf("bundlePlatforms = %q, %t; want %q, %t", got, ok, tc.want, !tc.refused)
			}
		})
	}
}

// TestStamp_ABundleListedTwiceOrOddly_IsRefused covers the set of bundles a
// release may not declare: one named more than once, said once whatever the
// count, and a platform that is not a string, which serves none.
func TestStamp_ABundleListedTwiceOrOddly_IsRefused(t *testing.T) {
	t.Parallel()

	server, err := parseJSON([]byte(`{"packages":[{"registryType":"mcpb"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	of := func(name, platforms string) stampBundle {
		list, listErr := parseJSON([]byte(platforms))
		if listErr != nil {
			t.Fatal(listErr)
		}
		return stampBundle{name: name, platforms: list.items}
	}
	mac, windows, linux := of("a.mcpb", `["darwin"]`), of("b.mcpb", `["win32"]`), of("c.mcpb", `["linux"]`)
	for _, tc := range []struct {
		name    string
		bundles []stampBundle
		want    []string
	}{
		{name: "one of each", bundles: []stampBundle{mac, windows, linux}},
		{name: "two of one", bundles: []stampBundle{mac, windows, linux, linux}, want: []string{"c.mcpb is given more than once", "linux is served by 2 bundles"}},
		{name: "two of the first", bundles: []stampBundle{mac, mac, windows, linux}, want: []string{"a.mcpb is given more than once", "darwin is served by 2 bundles"}},
		{name: "three of the first", bundles: []stampBundle{mac, mac, mac, windows, linux}, want: []string{"a.mcpb is given more than once", "darwin is served by 3 bundles"}},
		{name: "three of one", bundles: []stampBundle{linux, mac, linux, windows, linux}, want: []string{"c.mcpb is given more than once", "linux is served by 3 bundles"}},
		{name: "a platform that is a list", bundles: []stampBundle{mac, windows, of("c.mcpb", `[["linux"]]`)}, want: []string{`["linux"] is not a platform Claude Desktop reports`, "no bundle given serves linux"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			code := newStamp("", "9.8.7", "", &stdout, &stderr).checkBundles(server, tc.bundles)
			var want strings.Builder
			for _, problem := range tc.want {
				want.WriteString("ERROR: " + problem + "\n")
			}
			if len(tc.want) > 0 {
				want.WriteString("ERROR: the bundles given are not one per operating system; server.json was left as it was\n")
			}
			if (code != 0) != (len(tc.want) > 0) || stderr.String() != want.String() {
				t.Errorf("exit %d, stderr\n%swant\n%s", code, stderr.String(), want.String())
			}
		})
	}
}

// TestStamp_EntriesWithNothingToPin_AreLeftAlone covers the two rewrites over
// a server.json no recorded run holds: an identifier that is not a string is
// skipped while the ones after it are pinned, and a file with no image takes
// the digest given for one without a word.
func TestStamp_EntriesWithNothingToPin_AreLeftAlone(t *testing.T) {
	t.Parallel()

	const document = `{"packages":[{"registryType":"mcpb","identifier":7},{"registryType":"mcpb","identifier":"https://x.test/releases/latest/download/a.mcpb"}]}`
	server, err := parseJSON([]byte(document))
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	s := newStamp(t.TempDir(), "9.8.7", "sha256:"+strings.Repeat("a", 64), &stdout, &stderr)
	if code := s.pinImages(server); code != 0 || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Errorf("pinImages with no image = %d, stdout %q, stderr %q; want 0 and nothing said", code, stdout.String(), stderr.String())
	}
	if code := s.pinIdentifiers(server); code != 0 {
		t.Errorf("pinIdentifiers = %d, want 0", code)
	}
	want, err := parseJSON([]byte(strings.Replace(document, "latest/download", "download/v9.8.7", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if !server.equal(want) {
		t.Errorf("server.json became\n%swant\n%s", server.pretty(), want.pretty())
	}
}

// TestStamp_AnImageWithoutATag_IsGivenTheRelease verifies that an image
// reference is pinned to the release whatever it was pinned to before: a tag,
// a digest alone, or nothing.
func TestStamp_AnImageWithoutATag_IsGivenTheRelease(t *testing.T) {
	t.Parallel()

	digest := "sha256:" + strings.Repeat("b", 64)
	for _, identifier := range []string{"ghcr.io/a/b", "ghcr.io/a/b:1.0.0", "ghcr.io/a/b@sha256:0", "ghcr.io/a/b:1.0.0@sha256:0"} {
		t.Run(identifier, func(t *testing.T) {
			t.Parallel()

			server, err := parseJSON([]byte(`{"packages":[{"registryType":"oci","identifier":"` + identifier + `"}]}`))
			if err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			code := newStamp("", "9.8.7", digest, &stdout, &stderr).pinImages(server)
			want := "ghcr.io/a/b:9.8.7@" + digest
			if got := text(server.field("packages").items[0], "identifier"); code != 0 || got != want {
				t.Errorf("pinImages = %d, identifier %q; want 0 and %q", code, got, want)
			}
			if said := "OCI image reference pinned to " + want + "\n"; stdout.String() != said || stderr.Len() != 0 {
				t.Errorf("stdout %q, stderr %q; want %q and nothing", stdout.String(), stderr.String(), said)
			}
		})
	}
}

// TestStamp_ChecksumsThatAreADirectory_AreNotFound verifies that naming the
// dist directory instead of the checksums.txt in it ends the run before any
// manifest is read.
func TestStamp_ChecksumsThatAreADirectory_AreNotFound(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, root, "dist/checksums.txt", nil)
	var stdout, stderr bytes.Buffer
	code := runIn(root, []string{"stamp", "dist", "9.8.7"}, &stdout, &stderr, noEnv)
	if want := "ERROR: checksums file not found: dist\n"; code != 1 || stderr.String() != want || stdout.Len() != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q; want 1, nothing and %q", code, stdout.String(), stderr.String(), want)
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
