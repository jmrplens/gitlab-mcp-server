// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package standin

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

// echoEnv names, in a stand-in's Env, the variable whose value the stand-in
// prints instead of playing its Spec: how the tests read back what Load set.
const echoEnv = "STANDIN_TEST_ECHO"

// startedEnv marks a process [runStandIn] started, which must be a stand-in.
const startedEnv = "STANDIN_TEST_STARTED"

// TestMain plays a stand-in when this test binary was started as one, and
// runs the tests otherwise: through Main, as the packages that hold stand-ins
// do, so every test here that starts one holds Main to ending the process as
// its Spec says. A stand-in Main comes back from fails instead: running the
// tests there would start another, and that one another, without end.
func TestMain(m *testing.M) {
	if _, ok := Load(); ok {
		if name := os.Getenv(echoEnv); name != "" {
			fmt.Print(os.Getenv(name))
			os.Exit(0)
		}
	}
	Main()
	if os.Getenv(startedEnv) != "" {
		fmt.Fprintln(os.Stderr, "Main came back from a stand-in instead of playing it")
		os.Exit(125)
	}
	os.Exit(m.Run())
}

// runStandIn runs the stand-in at path with args and stdin and returns what
// it printed and its exit status.
func runStandIn(t *testing.T, path, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), path, args...) //#nosec G204 -- a stand-in this test wrote
	cmd.Env = append(os.Environ(), startedEnv+"=1")
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return out.String(), errOut.String(), exit.ExitCode()
	}
	if err != nil {
		t.Fatalf("running the stand-in: %v", err)
	}
	return out.String(), errOut.String(), 0
}

// TestWrite_StandIn_PrintsRecordsAndExitsAsItsSpecSays runs a stand-in as
// the program under test would, by its path, and holds it to every part of
// its Spec: the output streams, the exit status, the answer an argument
// selects, and what it records of its arguments and standard input.
func TestWrite_StandIn_PrintsRecordsAndExitsAsItsSpecSays(t *testing.T) {
	for _, tc := range []struct {
		name               string
		spec               Spec
		args               []string
		stdout, stderr     string
		code               int
		recordAs, recorded string
	}{
		{name: "prints and exits", spec: Spec{Stdout: "out\n", Stderr: "err\n", Exit: 3}, stdout: "out\n", stderr: "err\n", code: 3},
		{
			name:   "an argument selects its answer",
			spec:   Spec{Stdout: "default", ByArgument: map[string]string{"hw.memsize": "17179869184\n"}},
			args:   []string{"-n", "hw.memsize"},
			stdout: "17179869184\n",
		},
		{name: "no argument names an answer", spec: Spec{Stdout: "default", ByArgument: map[string]string{"x": "y"}}, args: []string{"z"}, stdout: "default"},
		{name: "records under the tool's name", spec: Spec{Stdout: "PNG"}, args: []string{"-w", "16"}, stdout: "PNG", recordAs: "tool", recorded: "-w\n16\n"},
		{name: "records under the name asked for", spec: Spec{RecordAs: "rsvg"}, args: []string{"a b"}, recordAs: "rsvg", recorded: "a b\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := t.TempDir()
			if tc.recordAs != "" {
				tc.spec.Record = record
			}
			path := Write(t, t.TempDir(), "tool", tc.spec)
			stdout, stderr, code := runStandIn(t, path, "the input", tc.args...)
			if stdout != tc.stdout || stderr != tc.stderr || code != tc.code {
				t.Errorf("stand-in printed %q and %q and exited %d, want %q and %q and %d", stdout, stderr, code, tc.stdout, tc.stderr, tc.code)
			}
			if tc.recordAs == "" {
				return
			}
			args, err := os.ReadFile(filepath.Join(record, tc.recordAs+".args"))
			if err != nil || string(args) != tc.recorded {
				t.Errorf("recorded arguments %q (%v), want %q", args, err, tc.recorded)
			}
			input, err := os.ReadFile(filepath.Join(record, tc.recordAs+".stdin"))
			if err != nil || string(input) != "the input" {
				t.Errorf("recorded standard input %q (%v), want the input", input, err)
			}
		})
	}
}

// TestWrite_Env_IsSetBeforeTheStandInRuns verifies that Load sets the
// variables a Spec names in the stand-in's own process, which is how a
// package whose own code plays the stand-in is told its part.
func TestWrite_Env_IsSetBeforeTheStandInRuns(t *testing.T) {
	path := Write(t, t.TempDir(), "server", Spec{Env: map[string]string{echoEnv: "STANDIN_TEST_MODE", "STANDIN_TEST_MODE": "ok"}})
	if stdout, _, code := runStandIn(t, path, ""); stdout != "ok" || code != 0 {
		t.Errorf("the stand-in read STANDIN_TEST_MODE as %q and exited %d, want ok and 0", stdout, code)
	}
}

// TestPath_NamesTheFileTheSystemStartsAProgramBy verifies the .exe that
// Windows starts a program by, added once and only there, and that it comes off
// again for the name the program answers to, there alone: elsewhere a name's
// extension is part of it. Path and Name are held to the system this runs on.
func TestPath_NamesTheFileTheSystemStartsAProgramBy(t *testing.T) {
	for _, tc := range []struct{ name, goos, program, file, named string }{
		{name: "Windows adds it", goos: "windows", program: "tool", file: "tool.exe", named: "tool"},
		{name: "Windows adds it once", goos: "windows", program: "tool.EXE", file: "tool.EXE", named: "tool"},
		{name: "Windows adds it to another extension", goos: "windows", program: "tool.sh", file: "tool.sh.exe", named: "tool.sh"},
		{name: "Linux adds nothing", goos: "linux", program: "tool", file: "tool", named: "tool"},
		{name: "Linux keeps an extension", goos: "linux", program: "tool.sh", file: "tool.sh", named: "tool.sh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := fileName(tc.goos, tc.program)
			if file != tc.file {
				t.Errorf("fileName(%s, %s) = %q, want %q", tc.goos, tc.program, file, tc.file)
			}
			if named := programName(tc.goos, tc.file); named != tc.named {
				t.Errorf("programName(%s, %s) = %q, want %q", tc.goos, tc.file, named, tc.named)
			}
		})
	}
	path := Path("dir", "tool")
	if want := filepath.Join("dir", fileName(runtime.GOOS, "tool")); path != want {
		t.Errorf("Path(dir, tool) = %q, want %q", path, want)
	}
	answerExecutable(t, path, nil)
	if got := Name(); got != "tool" {
		t.Errorf("Name() of the program at %s = %q, want tool", path, got)
	}
}

// answerExecutable makes the running binary path, or unknown when err is not
// nil, until the test ends.
func answerExecutable(t *testing.T, path string, err error) {
	t.Helper()
	previous := executable
	t.Cleanup(func() { executable = previous })
	executable = func() (string, error) { return path, err }
}

// abortedTest is a testing.TB that keeps the message its Fatal or Fatalf was
// given and ends the goroutine, as a real one does.
type abortedTest struct {
	testing.TB
	said string
}

// Helper marks nothing, since nothing reports a line of it.
func (*abortedTest) Helper() {}

// Fatal keeps args and ends the goroutine.
func (a *abortedTest) Fatal(args ...any) {
	a.said = fmt.Sprint(args...)
	runtime.Goexit()
}

// Fatalf keeps the message and ends the goroutine.
func (a *abortedTest) Fatalf(format string, args ...any) {
	a.said = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// TestWrite_AStandInThatCannotBeMade_FailsTheTestSayingWhich verifies that each
// step of writing a stand-in ends the test when it fails, naming the step and
// the file: a caller that went on would run whatever the PATH holds next under
// the stand-in's name, the real tool among them.
func TestWrite_AStandInThatCannotBeMade_FailsTheTestSayingWhich(t *testing.T) {
	base := t.TempDir()
	self := filepath.Join(base, "self")
	if err := os.WriteFile(self, []byte("the test binary"), 0o600); err != nil {
		t.Fatal(err)
	}
	// sequential: setup steps building the directories two cases below find in their way
	for _, taken := range []string{Path(filepath.Join(base, "binary"), "tool"), Path(filepath.Join(base, "spec"), "tool") + specSuffix} {
		if err := os.MkdirAll(taken, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name string
		self string
		err  error
		dir  string
		says []string
	}{
		{name: "the binary has no name", err: errors.New("no /proc"), dir: base, says: []string{"finding the test binary: no /proc"}},
		{name: "the binary is gone", self: filepath.Join(base, "gone"), dir: base, says: []string{"reading the test binary: ", "gone"}},
		{name: "a file holds the directory's name", self: self, dir: self, says: []string{"creating " + self + ": "}},
		{name: "a directory holds the stand-in's name", self: self, dir: filepath.Join(base, "binary"), says: []string{"writing the stand-in " + Path(filepath.Join(base, "binary"), "tool")}},
		{name: "a directory holds the spec's name", self: self, dir: filepath.Join(base, "spec"), says: []string{"writing the stand-in spec of " + Path(filepath.Join(base, "spec"), "tool")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answerExecutable(t, tc.self, tc.err)
			var aborted abortedTest
			returned := false
			done := make(chan struct{})
			go func() {
				defer close(done)
				Write(&aborted, tc.dir, "tool", Spec{})
				returned = true
			}()
			<-done
			if returned {
				t.Error("Write returned a stand-in it could not make, want the test ended")
			}
			for _, part := range tc.says {
				if !strings.Contains(aborted.said, part) {
					t.Errorf("Write ended the test with %q, want it to say %q", aborted.said, part)
				}
			}
		})
	}
}

// TestLoad_ABinaryThatCannotBeNamed_IsNoStandIn verifies that a process whose
// own path the system cannot tell is taken for the tests it holds, not for a
// stand-in, and has no name to play one under.
func TestLoad_ABinaryThatCannotBeNamed_IsNoStandIn(t *testing.T) {
	answerExecutable(t, "", errors.New("no /proc"))
	if spec, ok := Load(); ok {
		t.Errorf("Load() = %+v, true; want no stand-in", spec)
	}
	if name := Name(); name != "" {
		t.Errorf("Name() = %q, want none", name)
	}
}

// TestLoad_AVariableThatCannotBeSet_EndsTheStandInWith125 verifies that a
// stand-in handed a variable no environment can hold ends with the status no
// Spec names and says which, rather than playing a part it was not given.
func TestLoad_AVariableThatCannotBeSet_EndsTheStandInWith125(t *testing.T) {
	path := Write(t, t.TempDir(), "tool", Spec{Stdout: "never", Env: map[string]string{"NOT=A_NAME": "x"}})
	if stdout, stderr, code := runStandIn(t, path, ""); code != 125 || stdout != "" || !strings.Contains(stderr, "setting NOT=A_NAME: ") {
		t.Errorf("the stand-in printed %q and %q and exited %d, want nothing, the variable named and 125", stdout, stderr, code)
	}
}

// TestLoad_ABrokenSpec_EndsTheStandInWith125 verifies that a stand-in whose
// spec is there and does not decode, or cannot be read, ends with the status
// no Spec names, rather than answering as the tool would or running the tests.
func TestLoad_ABrokenSpec_EndsTheStandInWith125(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spoil func(spec string) error
	}{
		{name: "not JSON", spoil: func(spec string) error { return os.WriteFile(spec, []byte("{"), 0o600) }},
		{name: "a directory", spoil: func(spec string) error { return errors.Join(os.Remove(spec), os.Mkdir(spec, 0o750)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := Write(t, t.TempDir(), "tool", Spec{Stdout: "never"})
			if err := tc.spoil(path + specSuffix); err != nil {
				t.Fatal(err)
			}
			if stdout, stderr, code := runStandIn(t, path, ""); code != 125 || stdout != "" || !strings.Contains(stderr, "reading its spec") {
				t.Errorf("a broken spec printed %q and %q and exited %d, want nothing, the reason and 125", stdout, stderr, code)
			}
		})
	}
}

// TestLoad_TheSpecBesideTheBinary_IsReadAndItsEnvSet verifies what Load hands
// the process that is a stand-in: the whole Spec written beside its binary,
// with the variables it names set by the time it returns.
func TestLoad_TheSpecBesideTheBinary_IsReadAndItsEnvSet(t *testing.T) {
	t.Setenv("STANDIN_TEST_MODE", "unset")
	binary := filepath.Join(t.TempDir(), "tool")
	want := Spec{Stdout: "out", ByArgument: map[string]string{"-v": "1.2"}, Exit: 4, Env: map[string]string{"STANDIN_TEST_MODE": "ok"}}
	if err := WriteSpec(binary, want); err != nil {
		t.Fatal(err)
	}
	answerExecutable(t, binary, nil)
	spec, ok := Load()
	if !ok || !reflect.DeepEqual(spec, want) {
		t.Errorf("Load() = %+v, %t; want %+v", spec, ok, want)
	}
	if mode := os.Getenv("STANDIN_TEST_MODE"); mode != "ok" {
		t.Errorf("STANDIN_TEST_MODE is %q after Load, want ok", mode)
	}
}

// TestPlay_ASpec_AnswersAndRecordsOnlyWhatItSays verifies what playing a Spec
// writes: the answer of the first argument that has one and the standard
// output of a run none does, no record unless a directory is named, and the
// record's files under the name asked for or under the tool's own.
func TestPlay_ASpec_AnswersAndRecordsOnlyWhatItSays(t *testing.T) {
	answers := map[string]string{"-v": "1.2", "-h": "help"}
	for _, tc := range []struct {
		name    string
		spec    Spec
		record  bool
		args    []string
		stdout  string
		records []string
	}{
		{name: "the first argument with an answer decides", spec: Spec{Stdout: "default", ByArgument: answers}, args: []string{"x", "-h", "-v"}, stdout: "help"},
		{name: "the only argument has one", spec: Spec{Stdout: "default", ByArgument: answers}, args: []string{"-v"}, stdout: "1.2"},
		{name: "no argument has one", spec: Spec{Stdout: "default", ByArgument: answers}, args: []string{"x"}, stdout: "default"},
		{name: "recorded under the tool's name", record: true, args: []string{"a"}, records: []string{"tool.args", "tool.stdin"}},
		{name: "recorded under another name", spec: Spec{RecordAs: "rsvg"}, record: true, args: []string{"a"}, records: []string{"rsvg.args", "rsvg.stdin"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			if tc.record {
				tc.spec.Record = dir
			}
			tc.spec.Stderr, tc.spec.Exit = "err", 3
			var stdout, stderr strings.Builder
			code := tc.spec.Play("tool", tc.args, strings.NewReader("in"), &stdout, &stderr)
			if code != 3 || stdout.String() != tc.stdout || stderr.String() != "err" {
				t.Errorf("Play printed %q and %q and returned %d, want %q, %q and 3", stdout.String(), stderr.String(), code, tc.stdout, "err")
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			var left []string
			for _, entry := range entries {
				left = append(left, entry.Name())
			}
			if !slices.Equal(left, tc.records) {
				t.Errorf("Play left %q, want %q", left, tc.records)
			}
		})
	}
}

// TestPlay_ARecordThatCannotBeWritten_EndsWith125 verifies that a stand-in
// that cannot write its record says which half failed and ends with 125: its
// arguments when the directory is absent, its standard input when that
// cannot be read or a directory holds the name of its file.
func TestPlay_ARecordThatCannotBeWritten_EndsWith125(t *testing.T) {
	taken := t.TempDir()
	if err := os.Mkdir(filepath.Join(taken, "tool.stdin"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		record string
		stdin  io.Reader
		reason string
	}{
		{name: "no directory", record: filepath.Join(t.TempDir(), "absent"), stdin: strings.NewReader(""), reason: "recording its arguments"},
		{name: "the input's name is taken", record: taken, stdin: strings.NewReader("in"), reason: "recording its standard input"},
		{name: "the input cannot be read", record: t.TempDir(), stdin: iotest.ErrReader(errors.New("no input")), reason: "recording its standard input: no input"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			spec := Spec{Record: tc.record, Stdout: "never"}
			if code := spec.Play("tool", nil, tc.stdin, &stdout, &stderr); code != 125 || stdout.Len() != 0 || !strings.Contains(stderr.String(), tc.reason) {
				t.Errorf("Play printed %q and %q and returned %d, want nothing, %q and 125", stdout.String(), stderr.String(), code, tc.reason)
			}
		})
	}
}

// TestWriteSpec_ADirectoryThatIsAbsent_IsReported verifies that a spec that
// cannot be written beside its binary is an error naming the binary, since a
// copy with no spec would run as the tests.
func TestWriteSpec_ADirectoryThatIsAbsent_IsReported(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "absent", "tool")
	if err := WriteSpec(binary, Spec{}); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), binary) {
		t.Errorf("WriteSpec(%q) = %v, want an error naming it and wrapping os.ErrNotExist", binary, err)
	}
}
