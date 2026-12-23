// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// validate_pypi_test.go holds the validate-pypi subcommand to the checks
// scripts/validate_pypi.py made: the wheels the pypi subcommand writes
// validate, and each departure its suite planted is named, over wheels built
// from stand-in binaries the binary checks can read.
package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// pypiFixture builds the wheelhouse of a release tree and returns the tree
// and the wheelhouse.
func pypiFixture(t *testing.T, args ...string) (root, wheels string) {
	t.Helper()
	root = releaseTree(t)
	build(t, root, append([]string{"pypi", "--binaries", "dist", "--version", "9.8.7"}, args...)...)
	return root, filepath.Join(root, pypiOutDir)
}

// validatePypiFixture runs the offline checks over a wheelhouse, with twine
// reported as not installed, and returns the problems.
func validatePypiFixture(t *testing.T, root, wheels string) []string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	v := newValidation("validate-pypi", root, "9.8.7", testFloor, &stdout, &stderr)
	v.run = func(string, []string, string, ...string) ([]byte, error) { return nil, errors.New("no twine") }
	v.validatePypi(wheels, false)
	return v.problems
}

// TestValidatePypi_TheBuiltWheels_Validate verifies that the six wheels the
// pypi subcommand writes pass every offline check, and that the record of
// what was verified is taken out of the wheelhouse once read, which the
// publish step would refuse.
func TestValidatePypi_TheBuiltWheels_Validate(t *testing.T) {
	t.Parallel()

	root, wheels := pypiFixture(t)
	if problems := validatePypiFixture(t, root, wheels); len(problems) != 0 {
		t.Errorf("problems %q, want none", problems)
	}
	if _, err := os.Stat(filepath.Join(wheels, verifiedManifest)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("verified-binaries.json is still in the wheelhouse (%v)", err)
	}
}

// TestValidatePypi_EachDeparture_IsNamed plants each defect the script's
// suite planted, one at a time, and requires a problem naming it.
func TestValidatePypi_EachDeparture_IsNamed(t *testing.T) {
	t.Parallel()

	distInfo := pypiNorm + "-9.8.7.dist-info"
	metadata, licenses, record := distInfo+"/METADATA", distInfo+"/licenses/", distInfo+"/RECORD"
	linux := releasePlatforms[0]
	wheel := pypiWheelName("9.8.7", linux.wheelTag)
	binaryEntry := pypiNorm + "-9.8.7.data/scripts/" + binaryName
	for _, tc := range []struct {
		name   string
		edit   func([]zipFixtureEntry) []zipFixtureEntry
		before func(t *testing.T, root, wheels string)
		want   string
	}{
		{name: "metadata 2.1", edit: editEntry(metadata, "Metadata-Version: 2.4", "Metadata-Version: 2.1"), want: `Metadata-Version is "2.1"`},
		{name: "another expression", edit: editEntry(metadata, "License-Expression: MIT", "License-Expression: Apache-2.0"), want: `License-Expression is "Apache-2.0"`},
		{name: "legacy field", edit: editEntry(metadata, "License-Expression: MIT", "License-Expression: MIT\nLicense: MIT"), want: "legacy License field"},
		{name: "license classifier", edit: editEntry(metadata, "Classifier: Development", "Classifier: License :: OSI Approved :: MIT License\nClassifier: Development"), want: "License :: OSI Approved :: MIT License"},
		{name: "no License-File for the license", edit: editEntry(metadata, "License-File: LICENSE\n", ""), want: `License-File declares ["THIRD_PARTY_NOTICES"]`},
		{name: "declared and not shipped", edit: dropEntry(licenses + "LICENSE"), want: `holds ["THIRD_PARTY_NOTICES"] but METADATA declares ["LICENSE" "THIRD_PARTY_NOTICES"]`},
		{name: "shipped and not declared", edit: func(e []zipFixtureEntry) []zipFixtureEntry {
			return append(e, zipFixtureEntry{name: licenses + "EXTRA", data: []byte("extra"), mode: 0o100644})
		}, want: `holds ["EXTRA" "LICENSE" "THIRD_PARTY_NOTICES"]`},
		{name: "another license text", edit: replaceEntry(licenses+"LICENSE", []byte("Not the MIT License\n")), want: "is not the repository's LICENSE"},
		{name: "notices without the header", edit: replaceEntry(licenses+noticesName, []byte("some other text\n")), want: "does not open with the generator's header"},
		{name: "other notices", edit: replaceEntry(licenses+noticesName, []byte(noticesHeader+"\nanother body\n")), want: "THIRD_PARTY_NOTICES is sha256"},
		{name: "RECORD without its type bits", edit: setMode(record, 0o644), want: "RECORD is not a regular file (mode 644)"},
		{name: "no Issues URL", edit: editEntry(metadata, "Project-URL: Issues, ", "Project-URL: Tracker, "), want: `Project-URL "Issues" is ""`},
		{name: "another Security URL", edit: editEntry(metadata, "security/policy", "security"), want: `Project-URL "Security" is "https://github.com/jmrplens/gitlab-mcp-server/security"`},
		{name: "a RECORD that lies", edit: editEntry(metadata, "Author: jmrplens", "Author: someone"), want: "RECORD mismatch for " + metadata},
		{name: "the ownership token lost", edit: editEntry(metadata, mcpNameToken, "mcp-name: other"), want: "lost the MCP Registry ownership token"},
		{name: "another tag", edit: editEntry(distInfo+"/WHEEL", "Tag: py3-none-", "Tag: py2-none-"), want: "WHEEL tag disagrees"},
		{name: "purelib", edit: editEntry(distInfo+"/WHEEL", "Root-Is-Purelib: false", "Root-Is-Purelib: true"), want: "must be platlib"},
		{name: "no console script", edit: editEntry(distInfo+"/entry_points.txt", pypiDist+" =", "other ="), want: "console script named after the distribution"},
		{name: "the binary lost its execute bit", edit: setMode(binaryEntry, 0o100644), want: "execute bit"},
		{name: "a swapped binary", edit: replaceEntry(binaryEntry, standInBinary(linux, "swapped")), want: "signed checksums.txt named"},
		{name: "a binary for another machine", edit: replaceEntry(binaryEntry, standInBinary(releasePlatforms[1], "release")), want: "not for linux-amd64"},
		{name: "a binary past the glibc floor", edit: replaceEntry(binaryEntry, append(standInBinary(linux, "release"), "GLIBC_2.34"...)), want: "demands glibc 2.34"},
		{name: "no binary", edit: dropEntry(binaryEntry), want: "bundled binary " + binaryEntry + " missing"},
		{name: "a wheel missing", before: func(t *testing.T, _, wheels string) {
			t.Helper()
			if err := os.Remove(filepath.Join(wheels, wheel)); err != nil {
				t.Fatal(err)
			}
		}, want: "the release needs exactly"},
		{name: "a stray file", before: func(t *testing.T, _, wheels string) {
			t.Helper()
			writeFile(t, wheels, "notes.txt", []byte("scratch"))
		}, want: "files other than wheels"},
		{name: "not a zip", before: func(t *testing.T, _, wheels string) {
			t.Helper()
			writeFile(t, wheels, wheel, []byte("not a zip"))
		}, want: "not a zip archive"},
		{name: "a module that cannot be read", before: func(t *testing.T, _, wheels string) {
			t.Helper()
			corruptZipEntry(t, filepath.Join(wheels, wheel), "gitlab_mcp_server/__init__.py")
		}, want: "gitlab_mcp_server/__init__.py cannot be read"},
		{name: "METADATA that cannot be read", before: func(t *testing.T, _, wheels string) {
			t.Helper()
			corruptZipEntry(t, filepath.Join(wheels, wheel), metadata)
		}, want: metadata + " cannot be read"},
		{name: "METADATA compressed in a way nothing reads", before: func(t *testing.T, _, wheels string) {
			t.Helper()
			unknownMethod(t, filepath.Join(wheels, wheel), metadata)
		}, want: metadata + " cannot be read: zip: unsupported compression algorithm"},
		{name: "no Metadata-Version", edit: editEntry(metadata, "Metadata-Version: 2.4\n", ""), want: `Metadata-Version is ""`},
		{name: "no entry points", edit: dropEntry(distInfo + "/entry_points.txt"), want: distInfo + "/entry_points.txt missing"},
		{name: "a RECORD with the wrong size", edit: func(e []zipFixtureEntry) []zipFixtureEntry {
			for i := range e {
				if e[i].name == record {
					before, after, _ := strings.Cut(string(e[i].data), metadata+",")
					digest, rest, _ := strings.Cut(after, "\n")
					e[i].data = []byte(before + metadata + "," + digest + "0\n" + rest)
				}
			}
			return e
		}, want: "RECORD mismatch for " + metadata},
		{name: "a link for a binary", edit: setMode(binaryEntry, 0o120755), want: "with the execute bit (pip honors the bits only on one), got mode 120755"},
		{name: "a license that cannot be read", before: func(t *testing.T, _, wheels string) {
			t.Helper()
			corruptZipEntry(t, filepath.Join(wheels, wheel), licenses+licensePath)
		}, want: licenses + "LICENSE is not the repository's LICENSE"},
		{name: "no notices", edit: dropEntry(licenses + noticesName), want: `holds ["LICENSE"] but METADATA declares ["LICENSE" "THIRD_PARTY_NOTICES"]`},
		{name: "no record of what was verified", before: func(t *testing.T, _, wheels string) {
			t.Helper()
			if err := os.Remove(filepath.Join(wheels, verifiedManifest)); err != nil {
				t.Fatal(err)
			}
		}, want: "assembled without verified-binaries.json"},
		{name: "a RECORD line short of a field", edit: editEntry(record, metadata+",", metadata+";"), want: `is not path,digest,size`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root, wheels := pypiFixture(t)
			if tc.edit != nil {
				rewriteZip(t, filepath.Join(wheels, wheel), tc.edit)
			}
			if tc.before != nil {
				tc.before(t, root, wheels)
			}
			wantProblem(t, validatePypiFixture(t, root, wheels), tc.want)
		})
	}
}

// corruptZipEntry flips a byte in the middle of entry's stored data in the
// archive at file, so the archive still opens and reading that entry fails.
func corruptZipEntry(t *testing.T, file, entry string) {
	t.Helper()
	archive, err := zip.OpenReader(file)
	if err != nil {
		t.Fatal(err)
	}
	var offset int64 = -1
	for _, f := range archive.File {
		if f.Name == entry {
			start, offsetErr := f.DataOffset()
			if offsetErr != nil {
				t.Fatal(offsetErr)
			}
			offset = start + int64(f.CompressedSize64/2) //#nosec G115 -- an entry of a test wheel, a few KiB
		}
	}
	if closeErr := archive.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if offset < 0 {
		t.Fatalf("%s holds no %s", file, entry)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	data[offset] ^= 0xff
	if err = os.WriteFile(file, data, 0o600); err != nil { //#nosec G703 -- a wheel the test built in its own temporary directory
		t.Fatal(err)
	}
}

// unknownMethod records entry in the central directory of the archive at file
// as compressed by a method archive/zip has no reader for.
func unknownMethod(t *testing.T, file, entry string) {
	t.Helper()
	data, err := os.ReadFile(file) //#nosec G304 -- a wheel the test built
	if err != nil {
		t.Fatal(err)
	}
	const nameAt, methodAt = 46, 10
	for at := 0; ; at++ {
		next := bytes.Index(data[at:], []byte("PK\x01\x02"))
		if next < 0 {
			t.Fatalf("%s lists no %s", file, entry)
		}
		at += next
		if bytes.HasPrefix(data[at+nameAt:], []byte(entry)) {
			binary.LittleEndian.PutUint16(data[at+methodAt:], 0xfffe)
			break
		}
	}
	if err = os.WriteFile(file, data, 0o600); err != nil { //#nosec G703 -- a wheel the test built in its own temporary directory
		t.Fatal(err)
	}
}

// TestValidatePypi_TheGlibcATagPromises_IsTheNewestAllowed holds the Linux
// binary to glibc 2.17 exactly: a symbol of that version is what the tag
// promises, and one of the next minor or the next major is not.
func TestValidatePypi_TheGlibcATagPromises_IsTheNewestAllowed(t *testing.T) {
	t.Parallel()

	linux := releasePlatforms[0]
	for symbol, refused := range map[string]string{
		"GLIBC_1.99": "", "GLIBC_2.17": "",
		"GLIBC_2.18": "demands glibc 2.18 but the tag promises 2.17", "GLIBC_3.0": "demands glibc 3.0 but the tag promises 2.17",
	} {
		t.Run(symbol, func(t *testing.T) {
			t.Parallel()

			root, wheels := pypiFixture(t)
			rewriteZip(t, filepath.Join(wheels, pypiWheelName("9.8.7", linux.wheelTag)),
				replaceEntry(pypiNorm+"-9.8.7.data/scripts/"+binaryName, append(standInBinary(linux, "release"), symbol...)))
			problems := validatePypiFixture(t, root, wheels)
			if refused != "" {
				wantProblem(t, problems, refused)
				return
			}
			if slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, "demands glibc") }) {
				t.Errorf("problems %q, want none about glibc", problems)
			}
		})
	}
}

// TestHostPlatform_ASystemAndAMachine_NameTheOneOfBoth covers the platform
// a host installs: its system's and its machine's, and none when the release
// builds the one without the other.
func TestHostPlatform_ASystemAndAMachine_NameTheOneOfBoth(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ goos, goarch, key string }{
		{goos: "linux", goarch: "arm64", key: "linux-arm64"},
		{goos: "windows", goarch: "amd64", key: "windows-amd64"},
		{goos: "linux", goarch: "riscv64"},
		{goos: "freebsd", goarch: "amd64"},
	} {
		t.Run(tc.goos+"/"+tc.goarch, func(t *testing.T) {
			t.Parallel()

			if p, ok := hostPlatform(tc.goos, tc.goarch); p.key != tc.key || ok != (tc.key != "") {
				t.Errorf("hostPlatform = %q, %t; want %q", p.key, ok, tc.key)
			}
		})
	}
}

// TestValidatePypi_NoWheelOfTheRelease_RunsNothing covers a wheelhouse that
// holds wheels, none of them the release's: that is the problem, and neither
// twine nor an install is run over it.
func TestValidatePypi_NoWheelOfTheRelease_RunsNothing(t *testing.T) {
	t.Parallel()

	root := releaseTree(t)
	writeFile(t, root, "wheels/other-1.0.0-py3-none-any.whl", []byte("not one of ours"))
	writeFile(t, root, "wheels/"+verifiedManifest, []byte(`{"version":"9.8.7","verified":true,"notices":"n"}`))
	var stdout, stderr bytes.Buffer
	v := newValidation("validate-pypi", root, "9.8.7", testFloor, &stdout, &stderr)
	v.run = func(_ string, _ []string, name string, _ ...string) ([]byte, error) {
		t.Errorf("the run started %s", name)
		return nil, errors.New("not run")
	}
	v.validatePypi(filepath.Join(root, "wheels"), true)
	if want := `the wheelhouse holds ["other-1.0.0-py3-none-any.whl"] but the release needs exactly [`; len(v.problems) != 1 || !strings.HasPrefix(v.problems[0], want) {
		t.Errorf("problems %q, want %q alone", v.problems, want)
	}
}

// TestValidatePypi_AWheelhouseThatIsNotThere_IsAProblem covers a directory
// name that is wrong: the run fails naming it, and nothing is installed.
func TestValidatePypi_AWheelhouseThatIsNotThere_IsAProblem(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	v := newValidation("validate-pypi", t.TempDir(), "9.8.7", testFloor, &stdout, &stderr)
	v.run = func(_ string, _ []string, name string, _ ...string) ([]byte, error) {
		t.Errorf("the run started %s", name)
		return nil, errors.New("not run")
	}
	absent := filepath.Join(t.TempDir(), "absent")
	v.validatePypi(absent, true)
	wantProblem(t, v.problems, "the wheelhouse "+absent+" cannot be read: ")
}

// TestValidatePypi_Install_OnAHostWithNoWheel_SaysSoAndPasses verifies that
// a machine the release builds no wheel for still passes sound wheels, with
// the handshake said as skipped and no virtual environment made.
func TestValidatePypi_Install_OnAHostWithNoWheel_SaysSoAndPasses(t *testing.T) {
	t.Parallel()

	root, wheels := pypiFixture(t)
	var stdout, stderr bytes.Buffer
	v := newValidation("validate-pypi", root, "9.8.7", testFloor, &stdout, &stderr)
	v.goos, v.goarch = "plan9", "mips"
	v.run = standInPython(t, "venv")
	v.validatePypi(wheels, true)
	if len(v.problems) != 0 || !strings.Contains(stdout.String(), "handshake: no wheel for plan9/mips, skipping the install") {
		t.Errorf("problems %q, stdout %q; want none and the skip said", v.problems, stdout.String())
	}
}

// TestValidatePypi_AnUnverifiedBuild_IsRefused covers a wheelhouse built
// with --allow-unverified.
func TestValidatePypi_AnUnverifiedBuild_IsRefused(t *testing.T) {
	t.Parallel()

	root := releaseTree(t)
	if err := os.Remove(filepath.Join(root, "dist", "checksums.txt")); err != nil {
		t.Fatal(err)
	}
	build(t, root, "pypi", "--binaries", "dist", "--version", "9.8.7", "--allow-unverified")
	wantProblem(t, validatePypiFixture(t, root, filepath.Join(root, pypiOutDir)), "packaged with --allow-unverified")
}

// TestValidatePypi_Twine_RunsWhenInstalledAndItsRefusalIsAProblem covers
// twine: skipped and said so where it is not installed, run strict where it
// is, and its refusal a problem.
func TestValidatePypi_Twine_RunsWhenInstalledAndItsRefusalIsAProblem(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name          string
		installed     bool
		refuses       bool
		stdout, want  string
		wantArguments string
	}{
		{name: "not installed", stdout: "twine: not installed here"},
		{name: "passes", installed: true, stdout: "twine: check --strict passed for 1 wheels", wantArguments: "-m twine check --strict w.whl"},
		{name: "refuses", installed: true, refuses: true, want: "twine check --strict refused the wheels"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			var ran []string
			v := newValidation("validate-pypi", t.TempDir(), "9.8.7", 1, &stdout, &stderr)
			v.run = func(_ string, _ []string, name string, args ...string) ([]byte, error) {
				if args[0] == "--version" {
					return []byte("Python 3.13.1\n"), nil
				}
				ran = append(ran, strings.Join(args, " "))
				if args[0] == "-c" && !tc.installed || args[0] == "-m" && tc.refuses {
					return []byte("refused"), errors.New("exit 1")
				}
				return nil, nil
			}
			v.twineCheck([]string{"w.whl"})
			if !strings.Contains(stdout.String(), tc.stdout) {
				t.Errorf("stdout %q, want %q", stdout.String(), tc.stdout)
			}
			if tc.want != "" {
				wantProblem(t, v.problems, tc.want)
			}
			if tc.wantArguments != "" && ran[len(ran)-1] != tc.wantArguments {
				t.Errorf("twine ran with %q, want %q", ran[len(ran)-1], tc.wantArguments)
			}
		})
	}
}

// TestPythonCandidates_NameTheInterpretersEachSystemShips verifies the
// order the interpreter is looked for in: python3, then python, and on
// Windows the py launcher python.org's installer ships, which has no
// python3.exe.
func TestPythonCandidates_NameTheInterpretersEachSystemShips(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		goos string
		want [][]string
	}{
		{goos: "linux", want: [][]string{{"python3"}, {"python"}}},
		{goos: "darwin", want: [][]string{{"python3"}, {"python"}}},
		{goos: "windows", want: [][]string{{"python3"}, {"python"}, {"py", "-3"}}},
	} {
		t.Run(tc.goos, func(t *testing.T) {
			t.Parallel()

			if got := pythonCandidates(tc.goos); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("pythonCandidates(%s) = %q, want %q", tc.goos, got, tc.want)
			}
		})
	}
}

// TestPythonCommand_TheFirstPython3_IsResolvedOnceAndUsedThroughout runs
// validate-pypi's interpreter lookup against stand-ins of Windows' three
// commands: a python3 that is the Store's alias and fails, a python that is
// Python 2, and the py launcher, which answers Python 3 and is the one
// twine then runs with. None answering is a problem naming all three.
func TestPythonCommand_TheFirstPython3_IsResolvedOnceAndUsedThroughout(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		answers  map[string]string
		want     string
		problem  string
		versions int
	}{
		{
			name:     "py -3 after a Store alias and a Python 2",
			answers:  map[string]string{"python": "Python 2.7.18", "py -3": "Python 3.13.1"},
			want:     "py -3 -m twine check --strict w.whl",
			versions: 3,
		},
		{name: "python3 first", answers: map[string]string{"python3": "Python 3.12.0\n", "py -3": "Python 3.13.1"}, want: "python3 -m twine check --strict w.whl", versions: 1},
		{name: "none", answers: map[string]string{"python": "Python 2.7.18"}, problem: "no Python 3 interpreter answered --version: tried python3, python, py -3", versions: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer
			var ran []string
			versions := 0
			v := newValidation("validate-pypi", t.TempDir(), "9.8.7", 1, &stdout, &stderr)
			v.pythons = pythonCandidates("windows")
			v.run = interpreterStandIns(tc.answers, &versions, &ran)
			v.twineCheck([]string{"w.whl"})
			v.pypiHandshake("validate_pypi.go")
			if versions != tc.versions {
				t.Errorf("asked %d interpreters for their version, want %d: the lookup runs once", versions, tc.versions)
			}
			if tc.problem != "" {
				wantProblem(t, v.problems, "handshake: "+tc.problem)
				if !strings.Contains(stdout.String(), "twine: "+tc.problem) {
					t.Errorf("stdout %q, want twine skipped with %q", stdout.String(), tc.problem)
				}
				return
			}
			if len(ran) == 0 || ran[len(ran)-1] != tc.want {
				t.Errorf("ran %q, want twine last run as %q", ran, tc.want)
			}
			wantProblem(t, v.problems, "handshake: "+strings.TrimSuffix(tc.want, " -m twine check --strict w.whl")+" -m venv failed")
		})
	}
}

// interpreterStandIns stands in for the interpreter commands: a command
// answers --version with its entry in answers, counted in versions, and
// fails as Windows does for one it cannot start when it has none; a venv
// fails, so the handshake stops there; every other command is recorded in
// ran and succeeds.
func interpreterStandIns(answers map[string]string, versions *int, ran *[]string) func(string, []string, string, ...string) ([]byte, error) {
	return func(dir string, _ []string, name string, args ...string) ([]byte, error) {
		command := strings.Join(append([]string{name}, args...), " ")
		if args[len(args)-1] == "--version" {
			*versions++
			answer, ok := answers[strings.TrimSuffix(command, " --version")]
			if !ok {
				return nil, errors.New("exit 9009")
			}
			return []byte(answer), nil
		}
		if strings.HasSuffix(command, "-m venv "+filepath.Join(dir, "venv")) {
			return []byte("no ensurepip"), errors.New("exit 1")
		}
		*ran = append(*ran, command)
		return nil, nil
	}
}

// TestValidatePypi_Install_DrivesBothConsoleScripts runs the install tier
// against a stand-in python3 and pip: the virtual environment is made, the
// wheel for this host installed, and both console scripts, the stand-in
// server here, answer the handshake. A failing venv or pip is a problem.
func TestValidatePypi_Install_DrivesBothConsoleScripts(t *testing.T) {
	t.Parallel()

	releaseHost(t)
	for _, tc := range []struct {
		name, fail, want string
	}{
		{name: "both scripts answer"},
		{name: "venv fails", fail: "venv", want: "python3 -m venv failed"},
		{name: "pip fails", fail: "pip", want: "pip install failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root, wheels := pypiFixture(t)
			var stdout, stderr bytes.Buffer
			v := newValidation("validate-pypi", root, "9.8.7", testFloor, &stdout, &stderr)
			v.run = standInPython(t, tc.fail)
			v.validatePypi(wheels, true)
			if tc.want != "" {
				wantProblem(t, v.problems, tc.want)
				return
			}
			if len(v.problems) != 0 {
				t.Fatalf("problems %q, want none", v.problems)
			}
			for _, command := range []string{binaryName, pypiDist} {
				if want := "handshake: " + command + " answered initialize with version 9.8.7"; !strings.Contains(stdout.String(), want) {
					t.Errorf("stdout %q, want %q", stdout.String(), want)
				}
			}
		})
	}
}

// TestValidatePypi_Install_ARelativeWheelhouse_IsFoundFromTheTemporaryDirectory
// verifies that a wheel named relative to the working directory, as the
// release names pypi/dist, reaches pip as a path it can open: pip runs in
// the handshake's temporary directory, where the relative path names
// nothing.
func TestValidatePypi_Install_ARelativeWheelhouse_IsFoundFromTheTemporaryDirectory(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	v := newValidation("validate-pypi", ".", "9.8.7", testFloor, &stdout, &stderr)
	v.run = standInPython(t, "")
	// Any file of this package's directory, the working directory of the
	// test, stands in for the wheel: the stand-in pip only opens it.
	v.pypiHandshake("validate_pypi.go")
	if len(v.problems) != 0 {
		t.Errorf("problems %q, want none", v.problems)
	}
}

// standInPython stands in for python3 and the virtual environment's pip:
// python3 answers as Python 3, twine is not installed, venv makes the
// scripts directory this system's venv makes, and pip lays out both console
// scripts as the stand-in server once it can open the wheel it was given,
// resolved from the directory it runs in as pip resolves it. fail names the
// step that fails instead, venv or pip.
func standInPython(t *testing.T, fail string) func(string, []string, string, ...string) ([]byte, error) {
	t.Helper()
	return func(dir string, _ []string, name string, args ...string) ([]byte, error) {
		switch {
		case args[0] == "--version":
			return []byte("Python 3.13.1\n"), nil
		case args[0] == "-c":
			return nil, errors.New("no twine")
		case args[0] == "-m" && args[1] == "venv":
			if fail == "venv" {
				return []byte("no ensurepip"), errors.New("exit 1")
			}
			scripts := "bin"
			if runtime.GOOS == "windows" {
				scripts = "Scripts"
			}
			return nil, os.MkdirAll(filepath.Join(args[2], scripts), 0o750)
		case filepath.Base(name) == "pip":
			if fail == "pip" {
				return []byte("no matching distribution"), errors.New("exit 1")
			}
			wheel := args[len(args)-1]
			if !filepath.IsAbs(wheel) {
				wheel = filepath.Join(dir, wheel)
			}
			if _, err := os.Stat(wheel); err != nil {
				return []byte("ERROR: Invalid wheel filename or file not found"), err
			}
			for _, command := range []string{binaryName, pypiDist} {
				writeStandIn(t, filepath.Dir(name), command, standInServer())
			}
			return nil, nil
		}
		return nil, errors.New("unexpected " + name)
	}
}

// TestRunValidatePypi_ReportsTheOutcome covers the subcommand around the
// checks: a wheelhouse that passes exits 0 and says so, and one that does
// not exits 1 with the count.
func TestRunValidatePypi_ReportsTheOutcome(t *testing.T) {
	t.Parallel()

	root, _ := pypiFixture(t)
	var stdout, stderr bytes.Buffer
	if code := runIn(root, []string{"validate-pypi", "--version", "9.8.7", "--no-install"}, &stdout, &stderr, noEnv); code != 1 {
		t.Errorf("exit %d over stand-ins below the real floor, want 1", code)
	}
	if !strings.Contains(stderr.String(), "release_packages validate-pypi: ") || !strings.Contains(stderr.String(), "failure(s)") {
		t.Errorf("stderr %q, want the failure count", stderr.String())
	}
	var ok bytes.Buffer
	v := newValidation("validate-pypi", root, "9.8.7", testFloor, &ok, &stderr)
	if code := v.finish("all wheels"); code != 0 || !strings.Contains(ok.String(), "validate-pypi: all wheels valid for version 9.8.7") {
		t.Errorf("finish = %d, %q, want 0 and the verdict", code, ok.String())
	}
}
