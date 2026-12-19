// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// toolName is how the usage and the findings name the command.
const toolName = "release_packages"

// usage is the command line of every subcommand.
const usage = `usage: release_packages mcpb VERSION [DIST]
       release_packages mcpb-manifest PLATFORM [MANIFEST]
       release_packages mcpb-manifests DIR
       release_packages server-json-packages [SERVER_JSON]
       release_packages npm --binaries DIR --version VERSION [--out DIR] [--allow-unverified]
       release_packages npm --sync-only --version VERSION
       release_packages pypi --binaries DIR --version VERSION [--out DIR] [--allow-unverified]
       release_packages nuget --binaries DIR --version VERSION [--out DIR] [--allow-unverified]
       release_packages validate-npm --version VERSION [--packages DIR] [--main DIR] [--no-install]
       release_packages validate-pypi --version VERSION [--wheels DIR] [--no-install]
       release_packages validate-nuget --version VERSION [--packages DIR] [--no-install]
       release_packages verify-published VERSION CHECKSUMS [--nuget-digests FILE] [--skip-npm] [--skip-pypi]
                        [--skip-nuget] [--retry-budget SECONDS] [--retry-delay SECONDS] [--nuget-deadline SECONDS]
       release_packages stamp CHECKSUMS VERSION [MCPB_FILES] [OCI_DIGEST]
       release_packages homebrew CHECKSUMS VERSION [TAP_DIR] [--dry-run]
`

// exitProcess is [os.Exit] behind a seam, so the code [runMain] decided is a
// value a test can read rather than the end of the test binary.
var exitProcess = os.Exit

func main() {
	exitProcess(runMain(os.Args[1:], os.Stdout, os.Stderr, os.Getenv))
}

// runMain runs the subcommand its first argument names, from the working
// directory, and returns the process exit code: 2 for arguments it cannot
// use, and otherwise what the subcommand decides.
func runMain(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	return runIn(".", args, stdout, stderr, getenv)
}

// runIn is runMain with the directory every relative path is read from.
func runIn(root string, args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	name, rest := args[0], args[1:]
	if code, known := runPositional(root, name, rest, stdout, stderr, getenv); known {
		return code
	}
	switch name {
	case "npm":
		return runNpm(root, rest, stdout, stderr)
	case "pypi":
		return runPypi(root, rest, stdout, stderr)
	case "nuget":
		return runNuget(root, rest, stdout, stderr)
	case "validate-npm":
		return runValidateNpm(root, rest, stdout, stderr)
	case "validate-pypi":
		return runValidatePypi(root, rest, stdout, stderr)
	case "validate-nuget":
		return runValidateNuget(root, rest, stdout, stderr)
	case "verify-published":
		return runVerifyPublished(root, rest, stdout, stderr)
	case "stamp":
		return runStamp(root, rest, stdout, stderr)
	case "homebrew":
		return runHomebrew(root, rest, stdout, stderr, os.Environ())
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "%s: unknown subcommand %q\n%s", toolName, name, usage)
		return 2
	}
}

// runPositional runs the subcommands that take positional arguments rather
// than flags, refusing a count of them the subcommand does not take; known is
// false for any other name.
func runPositional(root, name string, rest []string, stdout, stderr io.Writer, getenv func(string) string) (code int, known bool) {
	switch name {
	case "mcpb":
		if len(rest) >= 1 && len(rest) <= 2 {
			return newMcpbBuild(root, optional(rest, 1, "dist"), rest[0], stdout, stderr, getenv).run(), true
		}
	case "mcpb-manifest":
		if len(rest) >= 1 && len(rest) <= 2 {
			return printPlatformManifest(root, rest[0], optional(rest, 1, manifestPath), stdout, stderr), true
		}
	case "mcpb-manifests":
		if len(rest) == 1 {
			return writePlatformManifests(root, rest[0], stdout, stderr), true
		}
	case "server-json-packages":
		if len(rest) <= 1 {
			return newServerJSONCheck(root, optional(rest, 0, "server.json"), stdout, stderr, getenv).run(), true
		}
	default:
		return 0, false
	}
	fmt.Fprintf(stderr, "%s: %s takes other arguments\n%s", toolName, name, usage)
	return 2, true
}

// localPath is a path named relative to root, on disk, or the path itself
// when it is absolute.
func localPath(root, rel string) string {
	if filepath.IsAbs(rel) {
		return rel
	}
	return filepath.Join(root, filepath.FromSlash(rel))
}

// optional returns args[i], or fallback when there are not that many.
func optional(args []string, i int, fallback string) string {
	if i < len(args) {
		return args[i]
	}
	return fallback
}

// printPlatformManifest prints the manifest the per-OS bundle for platform
// carries, derived from the manifest at path, as `make check-mcpb` validates
// it.
func printPlatformManifest(root, platform, path string, stdout, stderr io.Writer) int {
	data, err := os.ReadFile(localPath(root, path)) //#nosec G304,G703 -- the manifest the operator named, read and never written
	var manifest *jsonValue
	if err == nil {
		manifest, err = parseJSON(data)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: %s could not be read as JSON: %v\n", toolName, path, err)
		return 1
	}
	derived, err := derivePlatformManifest(manifest, platform)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", toolName, err)
		return 1
	}
	_, err = stdout.Write(derived.pretty())
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", toolName, err)
		return 1
	}
	return 0
}

// writePlatformManifests is mcpb-manifests: the manifest of every per-OS
// bundle, derived from mcpb/manifest.json as mcpb-manifest prints it, written
// to dir/<platform>/manifest.json with mcpb/icon.png beside it, since the
// bundle CLI looks for the icon beside the manifest it validates. The two
// files of each platform are overwritten and nothing else in dir is touched,
// so a directory named by mistake loses nothing but files of those names.
func writePlatformManifests(root, dir string, stdout, stderr io.Writer) int {
	icon, err := os.ReadFile(localPath(root, iconPath)) //#nosec G304,G703 -- the committed icon of the tree the command runs in
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", toolName, err)
		return 1
	}
	out := localPath(root, dir)
	for _, platform := range desktopPlatforms {
		var manifest bytes.Buffer
		if code := printPlatformManifest(root, platform, manifestPath, &manifest, stderr); code != 0 {
			return code
		}
		target := filepath.Join(out, platform)
		err = os.MkdirAll(target, 0o750) //#nosec G703 -- the directory the person running the command named, below which it writes two files
		if err == nil {
			err = os.WriteFile(filepath.Join(target, "manifest.json"), manifest.Bytes(), 0o600) //#nosec G703 -- as above
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(target, "icon.png"), icon, 0o600) //#nosec G703 -- as above
		}
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", toolName, err)
			return 1
		}
		fmt.Fprintf(stdout, "%s manifest: %s\n", platform, filepath.Join(dir, platform, "manifest.json"))
	}
	return 0
}
