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
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
)

// echoEnv names, in a stand-in's Env, the variable whose value the stand-in
// prints instead of playing its Spec: how the tests read back what Load set.
const echoEnv = "STANDIN_TEST_ECHO"

// TestMain plays a stand-in when this test binary was started as one, and
// runs the tests otherwise.
func TestMain(m *testing.M) {
	if spec, ok := Load(); ok {
		if name := os.Getenv(echoEnv); name != "" {
			fmt.Print(os.Getenv(name))
			os.Exit(0)
		}
		os.Exit(spec.Play(Name(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// runStandIn runs the stand-in at path with args and stdin and returns what
// it printed and its exit status.
func runStandIn(t *testing.T, path, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), path, args...) //#nosec G204 -- a stand-in this test wrote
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
// Windows starts a program by, added once and only there.
func TestPath_NamesTheFileTheSystemStartsAProgramBy(t *testing.T) {
	want := filepath.Join("dir", "tool")
	if runtime.GOOS == "windows" {
		want += ".exe"
	}
	if got := Path("dir", "tool"); got != want {
		t.Errorf("Path(dir, tool) = %q, want %q", got, want)
	}
	if runtime.GOOS == "windows" {
		if got := Path("dir", "tool.exe"); got != want {
			t.Errorf("Path(dir, tool.exe) = %q, want %q", got, want)
		}
	}
}

// TestLoad_ABrokenSpec_EndsTheStandInWith125 verifies that a stand-in whose
// spec does not decode ends with the status no Spec names, rather than
// answering as the tool would.
func TestLoad_ABrokenSpec_EndsTheStandInWith125(t *testing.T) {
	path := Write(t, t.TempDir(), "tool", Spec{Stdout: "never"})
	if err := os.WriteFile(path+specSuffix, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if stdout, stderr, code := runStandIn(t, path, ""); code != 125 || stdout != "" || !strings.Contains(stderr, "reading its spec") {
		t.Errorf("a broken spec printed %q and %q and exited %d, want nothing, the reason and 125", stdout, stderr, code)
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
