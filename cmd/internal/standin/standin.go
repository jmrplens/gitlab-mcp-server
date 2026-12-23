// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package standin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cmdutil"
)

// specSuffix names the file beside a stand-in that holds its Spec.
const specSuffix = ".standin.json"

// Spec is what a stand-in does when the program under test runs it.
type Spec struct {
	// Stdout is printed on standard output, unless an argument names an
	// answer of ByArgument.
	Stdout string `json:"stdout,omitempty"`
	// ByArgument maps an argument to what is printed when the stand-in is
	// given it, for a tool whose answer depends on the question, as
	// sysctl's does on the key it is asked for. The first argument that
	// names an answer decides.
	ByArgument map[string]string `json:"by_argument,omitempty"`
	// Stderr is printed on standard error.
	Stderr string `json:"stderr,omitempty"`
	// Exit is the exit status.
	Exit int `json:"exit,omitempty"`
	// Record, when set, is a directory the stand-in writes what it was
	// handed into: <RecordAs>.args, one argument per line, and
	// <RecordAs>.stdin, everything it read on its standard input.
	Record string `json:"record,omitempty"`
	// RecordAs names the two record files, the tool's own name when empty.
	RecordAs string `json:"record_as,omitempty"`
	// Env is set in the stand-in's process before anything else runs, for
	// a stand-in whose part the test binary's own code plays.
	Env map[string]string `json:"env,omitempty"`
}

// executable is os.Executable, a variable so a test can answer for a system
// that cannot name the running binary, or names one that is gone.
var executable = os.Executable

// Path is the file a stand-in of name in dir is written to: name with the
// extension Windows starts a program by, and name alone elsewhere.
func Path(dir, name string) string {
	return filepath.Join(dir, fileName(runtime.GOOS, name))
}

// fileName is the file the system goos starts the program name by.
func fileName(goos, name string) string {
	if goos == "windows" && !strings.EqualFold(filepath.Ext(name), ".exe") {
		name += ".exe"
	}
	return name
}

// programName is the name the program in file is started by on the system
// goos, which is what fileName was given for it.
func programName(goos, file string) string {
	if goos == "windows" {
		file = strings.TrimSuffix(file, filepath.Ext(file))
	}
	return file
}

// Write makes a stand-in of name in dir that plays spec: a copy of the
// running test binary with spec beside it. It returns the stand-in's path
// and fails the test when either file cannot be written.
func Write(tb testing.TB, dir, name string, spec Spec) string {
	tb.Helper()
	self, err := executable()
	if err != nil {
		tb.Fatalf("finding the test binary: %v", err)
	}
	data, err := os.ReadFile(self) //#nosec G304 -- the running test binary
	if err != nil {
		tb.Fatalf("reading the test binary: %v", err)
	}
	path := Path(dir, name)
	if err = os.MkdirAll(dir, 0o750); err != nil {
		tb.Fatalf("creating %s: %v", dir, err)
	}
	if err = os.WriteFile(path, data, 0o700); err != nil { //#nosec G306,G703 -- an executable the test must start, in a directory the test named
		tb.Fatalf("writing the stand-in %s: %v", path, err)
	}
	if err = WriteSpec(path, spec); err != nil {
		tb.Fatal(err)
	}
	return path
}

// WriteSpec writes spec beside binary, for a caller that copies the test
// binary to binary itself.
func WriteSpec(binary string, spec Spec) error {
	// A Spec holds strings, an integer and maps of strings, all of which encode.
	data := cmdutil.Must(json.Marshal(spec))
	if err := os.WriteFile(binary+specSuffix, data, 0o600); err != nil { //#nosec G703 -- beside a stand-in the test wrote into its own directory
		return fmt.Errorf("writing the stand-in spec of %s: %w", binary, err)
	}
	return nil
}

// Load reports the Spec of the stand-in this process was started as, and
// sets its Env, or reports false for a process that is no stand-in. A spec
// that cannot be read ends the process with status 125, which no Spec
// names, so a broken stand-in is not read as the tool's own answer.
func Load() (Spec, bool) {
	self, err := executable()
	if err != nil {
		return Spec{}, false
	}
	data, err := os.ReadFile(self + specSuffix) //#nosec G304 -- beside the running executable
	if errors.Is(err, os.ErrNotExist) {
		return Spec{}, false
	}
	var spec Spec
	if err == nil {
		err = json.Unmarshal(data, &spec)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "stand-in %s: reading its spec: %v\n", self, err)
		os.Exit(125)
	}
	for name, value := range spec.Env {
		if err = os.Setenv(name, value); err != nil {
			fmt.Fprintf(os.Stderr, "stand-in %s: setting %s: %v\n", self, name, err)
			os.Exit(125)
		}
	}
	return spec, true
}

// Main plays the stand-in this process was started as and exits with its
// status, and returns at once in a process that is no stand-in. TestMain
// calls it before m.Run.
func Main() {
	spec, ok := Load()
	if !ok {
		return
	}
	os.Exit(spec.Play(Name(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// Name is the name the running stand-in was written under: its file name,
// without the .exe Path adds on Windows.
func Name() string {
	self, err := executable()
	if err != nil {
		return ""
	}
	return programName(runtime.GOOS, filepath.Base(self))
}

// Play does what s says for a stand-in named name given args, and returns
// its exit status.
func (s Spec) Play(name string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if s.Record != "" {
		as := s.RecordAs
		if as == "" {
			as = name
		}
		var lines strings.Builder
		for _, arg := range args {
			lines.WriteString(arg + "\n")
		}
		if err := os.WriteFile(filepath.Join(s.Record, as+".args"), []byte(lines.String()), 0o600); err != nil {
			fmt.Fprintf(stderr, "stand-in %s: recording its arguments: %v\n", name, err)
			return 125
		}
		input, err := io.ReadAll(stdin)
		if err == nil {
			err = os.WriteFile(filepath.Join(s.Record, as+".stdin"), input, 0o600)
		}
		if err != nil {
			fmt.Fprintf(stderr, "stand-in %s: recording its standard input: %v\n", name, err)
			return 125
		}
	}
	out := s.Stdout
	if i := slices.IndexFunc(args, func(arg string) bool { _, ok := s.ByArgument[arg]; return ok }); i >= 0 {
		out = s.ByArgument[args[i]]
	}
	_, _ = io.WriteString(stdout, out)
	_, _ = io.WriteString(stderr, s.Stderr)
	return s.Exit
}
