// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// validate_npm_test.go holds the structural tier of the validate-npm
// subcommand to the checks scripts/validate-npm.mjs made, over packages the
// npm subcommand built from stand-in binaries and packed by a stand-in for
// npm pack, which writes the tarball npm would from the directory: every
// file below package/, with its mode.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// fakePack tars and gzips dir as npm pack does, below package/ and with
// each file's mode. Windows reports no execute bit on a regular file, so
// there the archive gives the binary 0755 and every other file 0644, the
// modes the npm subcommand wrote and the host could not keep.
func fakePack(_ *validation, dir, dest string) (string, error) {
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	tw := tar.NewWriter(gz)
	err := filepath.WalkDir(dir, func(file string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(file) //#nosec G122 -- a package directory the test built
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, file)
		mode := int64(info.Mode().Perm())
		if runtime.GOOS == "windows" {
			mode = 0o644
			if name := filepath.Base(file); name == binaryName || name == binaryName+".exe" {
				mode = 0o755
			}
		}
		if stepErr := tw.WriteHeader(&tar.Header{Name: "package/" + filepath.ToSlash(rel), Mode: mode, Size: int64(len(data)), Typeflag: tar.TypeReg}); stepErr != nil {
			return stepErr
		}
		_, err = tw.Write(data)
		return err
	})
	if err != nil {
		return "", err
	}
	if stepErr := errors.Join(tw.Close(), gz.Close()); stepErr != nil {
		return "", stepErr
	}
	tgz := filepath.Join(dest, filepath.Base(dir)+".tgz")
	return tgz, os.WriteFile(tgz, out.Bytes(), 0o600)
}

// npmFixture builds the npm distribution of a release tree.
func npmFixture(t *testing.T) string {
	t.Helper()
	root := releaseTree(t)
	build(t, root, "npm", "--binaries", "dist", "--version", "9.8.7")
	return root
}

// newNpmRun returns a run of validate-npm over the distribution below root,
// packed by fakePack, and what it prints on stdout.
func newNpmRun(t *testing.T, root string) (*npmValidation, *bytes.Buffer) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	v := newValidation("validate-npm", root, "9.8.7", testFloor, &stdout, &stderr)
	n := newNpmValidation(v, filepath.Join(root, npmPackageDir), filepath.Join(root, npmMainDir), t.TempDir())
	n.pack = fakePack
	return n, &stdout
}

// validateNpmFixture runs the structural checks and returns the problems.
func validateNpmFixture(t *testing.T, root string) []string {
	t.Helper()
	n, _ := newNpmRun(t, root)
	n.structural()
	return n.problems
}

// TestValidateNpm_TheBuiltPackages_Validate verifies that the seven
// packages the npm subcommand writes pass every structural check.
func TestValidateNpm_TheBuiltPackages_Validate(t *testing.T) {
	t.Parallel()

	if problems := validateNpmFixture(t, npmFixture(t)); len(problems) != 0 {
		t.Errorf("problems %q, want none", problems)
	}
}

// editPackageJSON rewrites one package.json member.
func editPackageJSON(t *testing.T, file, key string, value any) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var pkg map[string]any
	if stepErr := json.Unmarshal(data, &pkg); stepErr != nil {
		t.Fatal(stepErr)
	}
	if value == nil {
		delete(pkg, key)
	} else {
		pkg[key] = value
	}
	data, err = json.Marshal(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if stepErr := os.WriteFile(file, data, 0o600); stepErr != nil {
		t.Fatal(stepErr)
	}
}

// TestValidateNpm_EachDefect_IsNamed plants each defect the script checked
// for, one at a time, and requires a problem naming it.
func TestValidateNpm_EachDefect_IsNamed(t *testing.T) {
	t.Parallel()

	linux := releasePlatforms[0]
	platformDir := func(root string, p releasePlatform) string { return filepath.Join(root, npmPackageDir, p.npmKey) }
	for _, tc := range []struct {
		name   string
		damage func(t *testing.T, root string)
		want   string
	}{
		{name: "another name", damage: func(t *testing.T, root string) {
			t.Helper()
			editPackageJSON(t, filepath.Join(platformDir(root, linux), "package.json"), "name", "other")
		}, want: "linux-x64: name is other"},
		{name: "another version", damage: func(t *testing.T, root string) {
			t.Helper()
			editPackageJSON(t, filepath.Join(platformDir(root, linux), "package.json"), "version", "1.0.0")
		}, want: "linux-x64: version 1.0.0, want 9.8.7"},
		{name: "another os", damage: func(t *testing.T, root string) {
			t.Helper()
			editPackageJSON(t, filepath.Join(platformDir(root, linux), "package.json"), "os", []string{"darwin"})
		}, want: "linux-x64: os"},
		{name: "another cpu", damage: func(t *testing.T, root string) {
			t.Helper()
			editPackageJSON(t, filepath.Join(platformDir(root, linux), "package.json"), "cpu", []string{"arm64"})
		}, want: "linux-x64: cpu"},
		{name: "no libc", damage: func(t *testing.T, root string) {
			t.Helper()
			editPackageJSON(t, filepath.Join(platformDir(root, linux), "package.json"), "libc", nil)
		}, want: "linux-x64: libc"},
		{name: "a package.json that is not JSON", damage: func(t *testing.T, root string) {
			t.Helper()
			writeFile(t, platformDir(root, linux), "package.json", []byte("{"))
		}, want: "linux-x64: package.json cannot be read"},
		{name: "the notices missing", damage: func(t *testing.T, root string) {
			t.Helper()
			if err := os.Remove(filepath.Join(platformDir(root, linux), noticesName)); err != nil {
				t.Fatal(err)
			}
		}, want: "linux-x64: the tarball ships"},
		{name: "another license", damage: func(t *testing.T, root string) {
			t.Helper()
			writeFile(t, platformDir(root, linux), licensePath, []byte("Not the MIT License\n"))
		}, want: "LICENSE in the tarball is not the repository's LICENSE"},
		{name: "other notices", damage: func(t *testing.T, root string) {
			t.Helper()
			writeFile(t, platformDir(root, linux), noticesName, []byte(noticesHeader+"\nanother body\n"))
		}, want: "THIRD_PARTY_NOTICES is sha256"},
		{name: "the execute bit lost", damage: func(t *testing.T, root string) {
			t.Helper()
			if runtime.GOOS == "windows" {
				t.Skip("Windows keeps no execute bit to lose, and fakePack restores the binary's")
			}
			if err := os.Chmod(filepath.Join(platformDir(root, linux), binaryName), 0o644); err != nil { //#nosec G302 -- the defect under test is a binary without its execute bit
				t.Fatal(err)
			}
		}, want: "the binary is not executable in the tarball"},
		{name: "a swapped binary", damage: func(t *testing.T, root string) {
			t.Helper()
			writeFile(t, platformDir(root, linux), binaryName, standInBinary(linux, "swapped"))
		}, want: "signed checksums.txt named"},
		{name: "a binary for another machine", damage: func(t *testing.T, root string) {
			t.Helper()
			writeFile(t, platformDir(root, linux), binaryName, standInBinary(releasePlatforms[1], "release"))
		}, want: "not for linux-amd64"},
		{name: "no binary", damage: func(t *testing.T, root string) {
			t.Helper()
			if err := os.Remove(filepath.Join(platformDir(root, linux), binaryName)); err != nil {
				t.Fatal(err)
			}
		}, want: "binary gitlab-mcp-server not in the tarball"},
		{name: "the launcher pinned to another version", damage: func(t *testing.T, root string) {
			t.Helper()
			editPackageJSON(t, filepath.Join(root, npmMainDir, "package.json"), "optionalDependencies", map[string]string{})
		}, want: "main: optionalDependency @jmrp.io/gitlab-mcp-server-linux-x64 pinned"},
		{name: "the launcher without its bin", damage: func(t *testing.T, root string) {
			t.Helper()
			editPackageJSON(t, filepath.Join(root, npmMainDir, "package.json"), "bin", nil)
		}, want: "main: bin does not point at cli.js"},
		{name: "the launcher under another name", damage: func(t *testing.T, root string) {
			t.Helper()
			editPackageJSON(t, filepath.Join(root, npmMainDir, "package.json"), "name", "other")
		}, want: "main: name is other"},
		{name: "the launcher of another version", damage: func(t *testing.T, root string) {
			t.Helper()
			editPackageJSON(t, filepath.Join(root, npmMainDir, "package.json"), "version", "1.0.0")
		}, want: "main: version 1.0.0, want 9.8.7"},
		{name: "the launcher without its package.json", damage: func(t *testing.T, root string) {
			t.Helper()
			if err := os.Remove(filepath.Join(root, npmMainDir, "package.json")); err != nil {
				t.Fatal(err)
			}
		}, want: "main: package.json cannot be read"},
		{name: "the license missing", damage: func(t *testing.T, root string) {
			t.Helper()
			if err := os.Remove(filepath.Join(platformDir(root, linux), licensePath)); err != nil {
				t.Fatal(err)
			}
		}, want: `linux-x64: the tarball ships ["README.md" "THIRD_PARTY_NOTICES"`},
		{name: "no record of what was verified", damage: func(t *testing.T, root string) {
			t.Helper()
			if err := os.Remove(filepath.Join(root, npmPackageDir, verifiedManifest)); err != nil {
				t.Fatal(err)
			}
		}, want: "assembled without verified-binaries.json"},
		{name: "a stray file in the launcher", damage: func(t *testing.T, root string) {
			t.Helper()
			writeFile(t, filepath.Join(root, npmMainDir), "notes.txt", []byte("scratch"))
		}, want: "main: the tarball ships"},
		{name: "an unverified build", damage: func(t *testing.T, root string) {
			t.Helper()
			writeFile(t, filepath.Join(root, npmPackageDir), verifiedManifest, []byte(`{"version":"9.8.7","verified":false,"notices":"x"}`))
		}, want: "packaged with --allow-unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := npmFixture(t)
			tc.damage(t, root)
			wantProblem(t, validateNpmFixture(t, root), tc.want)
		})
	}
}

// TestValidateNpm_APackerThatFails_IsAProblem covers npm pack failing and a
// tarball that cannot be read.
func TestValidateNpm_APackerThatFails_IsAProblem(t *testing.T) {
	t.Parallel()

	root := npmFixture(t)
	for _, tc := range []struct {
		name string
		pack func(*validation, string, string) (string, error)
		want string
	}{
		{name: "pack fails", pack: func(*validation, string, string) (string, error) { return "", errors.New("npm pack failed") }, want: "npm pack failed"},
		{name: "not a tarball", pack: func(_ *validation, _, dest string) (string, error) {
			file := filepath.Join(dest, "x.tgz")
			return file, os.WriteFile(file, []byte("not gzip"), 0o600)
		}, want: "cannot be read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			n, _ := newNpmRun(t, root)
			n.pack = tc.pack
			n.structural()
			wantProblem(t, n.problems, tc.want)
		})
	}
}

// gzipOf is what write writes, gzipped.
func gzipOf(t *testing.T, write func(io.Writer) error) []byte {
	t.Helper()
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	if err := errors.Join(write(gz), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// TestReadTarball_WhatItCannotReadWhole_IsRefused covers a tarball that is
// absent, one with a damaged header, one cut in the middle of a file, and one
// whose directory entry is passed over: only regular files are what a package
// ships.
func TestReadTarball_WhatItCannotReadWhole_IsRefused(t *testing.T) {
	t.Parallel()

	file := &tar.Header{Name: "package/cli.js", Mode: 0o755, Size: 4, Typeflag: tar.TypeReg}
	for _, tc := range []struct {
		name    string
		data    []byte
		want    []string
		refused error
	}{
		{name: "absent", refused: os.ErrNotExist},
		{name: "a damaged header", data: gzipOf(t, func(w io.Writer) error {
			_, err := w.Write(bytes.Repeat([]byte("x"), 512))
			return err
		}), refused: tar.ErrHeader},
		{name: "cut in a file", data: gzipOf(t, func(w io.Writer) error {
			tw := tar.NewWriter(w)
			err := tw.WriteHeader(file)
			_, writeErr := tw.Write([]byte("no"))
			return errors.Join(err, writeErr)
		}), refused: io.ErrUnexpectedEOF},
		{name: "a directory beside a file", data: gzipOf(t, func(w io.Writer) error {
			tw := tar.NewWriter(w)
			err := errors.Join(tw.WriteHeader(&tar.Header{Name: "package/", Mode: 0o755, Typeflag: tar.TypeDir}), tw.WriteHeader(file))
			_, writeErr := tw.Write([]byte("node"))
			return errors.Join(err, writeErr, tw.Close())
		}), want: []string{"cli.js"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "p.tgz")
			if tc.data != nil {
				if err := os.WriteFile(path, tc.data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			entries, err := readTarball(path)
			if !errors.Is(err, tc.refused) || !slices.Equal(mapKeys(entries), tc.want) {
				t.Errorf("readTarball = %q, %v; want %q, %v", mapKeys(entries), err, tc.want, tc.refused)
			}
		})
	}
}

// TestValidateNpm_TheInstallTier_RunsOnlyWhenAskedAndSound verifies when the
// packages are installed: never with --no-install, said as skipped, and never
// after a structural problem, so npm is not handed a package already known
// to be broken; and that on a host the release builds nothing for the tier is
// said to have nothing to run rather than failed.
func TestValidateNpm_TheInstallTier_RunsOnlyWhenAskedAndSound(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, said string
		install    bool
		damaged    bool
	}{
		{name: "not asked", said: "runtime: skipped (--no-install)"},
		{name: "a structural problem", install: true, damaged: true},
		{name: "no package for the host", install: true, said: "runtime: host is plan9/mips, no matching package to run; structural checks only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := npmFixture(t)
			if tc.damaged {
				writeFile(t, filepath.Join(root, npmMainDir), "notes.txt", []byte("scratch"))
			}
			n, stdout := newNpmRun(t, root)
			n.goos, n.goarch = "plan9", "mips"
			n.run = func(_ string, _ []string, name string, _ ...string) ([]byte, error) {
				t.Errorf("the run started %s", name)
				return nil, errors.New("not run")
			}
			n.validateNpm(tc.install)
			if (len(n.problems) != 0) != tc.damaged {
				t.Errorf("problems %q, want some only over a damaged package", n.problems)
			}
			if runtimeSaid := strings.Contains(stdout.String(), "runtime: "); runtimeSaid != (tc.said != "") || !strings.Contains(stdout.String(), tc.said) {
				t.Errorf("stdout %q, want it to say %q of the runtime", stdout.String(), tc.said)
			}
		})
	}
}

// TestValidateNpm_Install_AStepBeforeNpm_IsAProblem covers what the install
// tier does before it runs npm install: packing the platform package and the
// launcher, and laying out the project they are installed into. Each failure
// is one problem, and npm is never run.
func TestValidateNpm_Install_AStepBeforeNpm_IsAProblem(t *testing.T) {
	t.Parallel()

	host := releaseHost(t)
	packFails := func(base string) func(*validation, string, string) (string, error) {
		return func(_ *validation, dir, _ string) (string, error) {
			if filepath.Base(dir) == base {
				return "", errors.New("cannot pack " + base)
			}
			return "packed.tgz", nil
		}
	}
	for _, tc := range []struct {
		name, want string
		pack       func(*validation, string, string) (string, error)
		noWork     bool
	}{
		{name: "the platform package", pack: packFails(host.npmKey), want: "runtime: cannot pack " + host.npmKey},
		{name: "the launcher", pack: packFails("gitlab-mcp-server"), want: "runtime: cannot pack gitlab-mcp-server"},
		{name: "the project", pack: packFails("none"), noWork: true, want: "runtime: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			n, _ := newNpmRun(t, t.TempDir())
			n.pack = tc.pack
			if tc.noWork {
				n.work = filepath.Join(n.work, "absent")
			}
			n.run = func(_ string, _ []string, name string, _ ...string) ([]byte, error) {
				t.Errorf("the run started %s", name)
				return nil, errors.New("not run")
			}
			n.install()
			if len(n.problems) != 1 || !strings.HasPrefix(n.problems[0], tc.want) {
				t.Errorf("problems %q, want one saying %q", n.problems, tc.want)
			}
		})
	}
}

// TestNpmPack_ReadsTheTarballNpmNames covers the real packer's reading of
// npm pack's answer: the last line it prints is the tarball's name.
func TestNpmPack_ReadsTheTarballNpmNames(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	v := newValidation("validate-npm", t.TempDir(), "9.8.7", 1, &stdout, &stderr)
	v.run = func(_ string, _ []string, name string, args ...string) ([]byte, error) {
		if name != "npm" || strings.Join(args, " ") != "pack --pack-destination /dest --silent" {
			return nil, errors.New("unexpected " + name + " " + strings.Join(args, " "))
		}
		return []byte("npm notice\nx-9.8.7.tgz\n"), nil
	}
	got, err := npmPack(v, "/pkg", "/dest")
	if err != nil || got != filepath.Join("/dest", "x-9.8.7.tgz") {
		t.Errorf("npmPack = %q, %v, want /dest/x-9.8.7.tgz", got, err)
	}
	v.run = func(string, []string, string, ...string) ([]byte, error) { return []byte("E404"), errors.New("exit 1") }
	if _, packErr := npmPack(v, "/pkg", "/dest"); packErr == nil || !strings.Contains(packErr.Error(), "E404") {
		t.Errorf("npmPack over a failing npm = %v, want its output named", packErr)
	}
}

// TestRunValidateNpm_ReportsTheOutcome covers the subcommand around the
// checks: with --no-install it runs the structural tier alone and says so.
func TestRunValidateNpm_ReportsTheOutcome(t *testing.T) {
	t.Parallel()

	root := npmFixture(t)
	var stdout, stderr bytes.Buffer
	code := runIn(root, []string{"validate-npm", "--version", "9.8.7", "--no-install"}, &stdout, &stderr, noEnv)
	if code != 1 || !strings.Contains(stdout.String(), "runtime: skipped (--no-install)") {
		t.Errorf("exit %d, stdout %q, want 1 over stand-ins and npm missing or below the floor, and the skip said", code, stdout.String())
	}
}
