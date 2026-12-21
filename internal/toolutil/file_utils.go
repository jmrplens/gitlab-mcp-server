// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/progress"
)

// DefaultMaxFileSize re-exports the upload size limit from config as the single
// source of truth for tool utilities.
const (
	DefaultMaxFileSize = config.DefaultMaxFileSize
	// ImportArchiveAllowlistEnv names extra directories allowed for local
	// GitLab project/group import archives, separated by the OS path-list separator.
	ImportArchiveAllowlistEnv = "GITLAB_MCP_ALLOWED_IMPORT_DIRS"
	// UploadDirAllowlistEnv names extra directories a tool may READ a local
	// file from (every file_path input), separated by the OS path-list
	// separator. The working directory and the OS temp directory are always
	// allowed.
	UploadDirAllowlistEnv = "GITLAB_MCP_ALLOWED_UPLOAD_DIRS"
	// DownloadDirAllowlistEnv names extra directories a tool may WRITE a
	// downloaded file into (output_path), separated by the OS path-list
	// separator. The working directory and the OS temp directory are always
	// allowed.
	DownloadDirAllowlistEnv = "GITLAB_MCP_ALLOWED_DOWNLOAD_DIRS"
)

// The three allow-lists without their prefix, the names [config.Getenv] reads
// them under, on the configuration package's list since issue 957. The
// exported names above spell each in full, which is what a refusal tells an
// operator to set.
const (
	importArchiveAllowlistSetting = "ALLOWED_IMPORT_DIRS"
	uploadDirAllowlistSetting     = "ALLOWED_UPLOAD_DIRS"
	downloadDirAllowlistSetting   = "ALLOWED_DOWNLOAD_DIRS"
)

// The file-system calls below run on a path that was already resolved through
// every symlink and checked, so each fails only when the file is removed or
// replaced in between, or, for the ancestor walk, only on a file system with
// no root at all. No input can schedule either, so they are package variables
// a test replaces to take the branch that refuses the answer, and the branch
// is kept because a race is exactly what it is there for.
var (
	lstatResolved        = os.Lstat
	statResolved         = os.Stat
	openResolved         = openLeafNoFollow
	evalAncestorSymlinks = filepath.EvalSymlinks
	openedPath           = descriptorPath
)

// onRootVolume is [descriptorOnRootVolume], which only Windows is asked, so a
// test on another platform replaces it to take the branches of
// [unnamedOnRootVolume] that a volume unable to name a handle takes.
var onRootVolume = descriptorOnRootVolume

// readRoot is [holdRoot]. A root on a volume that cannot name a handle, or
// one whose volume cannot be read, is not something a test runner has, so a
// test replaces it to stand in for what such a root's handle tells.
var readRoot = holdRoot

// workingDir and absPath are os.Getwd and filepath.Abs, which fail when the
// process's working directory cannot be read. A test can arrange that only on
// Linux, by removing the directory under the process: Windows will not remove
// it, and macOS still answers from its name cache. They are package variables
// so that every platform's tests take the branches that refuse a relative path
// then (issue 1212).
var (
	workingDir = os.Getwd
	absPath    = filepath.Abs
)

// localFilesystemAllowed reports whether tool handlers may name paths on the
// machine the server runs on. It is the transport distinction, not a knob: a
// stdio server runs on the same machine as the person driving it, and naming a
// file by path is the whole point of file_path; a server reached over HTTP is
// talking to somebody who has no files here, so every path they can name
// belongs to someone else. See [SetLocalFilesystemAccess].
var localFilesystemAllowed atomic.Bool

func init() {
	localFilesystemAllowed.Store(localFilesystemAllowedFor(os.Args))
}

// localFilesystemAllowedFor is the inference init makes from the process
// arguments: local paths are honored unless those arguments start the HTTP
// transport. It is a function of its own so both answers can be asked of it,
// which init, run once per process, cannot be.
func localFilesystemAllowedFor(args []string) bool {
	return !httpTransportConfigured(args)
}

// SetLocalFilesystemAccess overrides the transport inference for this process:
// pass false to refuse every caller-supplied local path, true to allow the
// allow-listed roots. Call it before any tool handler runs.
//
// The default is inferred from the process arguments rather than configured,
// so a deployment that never heard of this policy still gets the right answer:
// an operator who forgets a flag would otherwise be the one running the
// exposed server. An explicit call always wins over the inference.
func SetLocalFilesystemAccess(allowed bool) { localFilesystemAllowed.Store(allowed) }

// LocalFilesystemAccessAllowed reports whether caller-supplied local paths are
// honored in this process.
func LocalFilesystemAccessAllowed() bool { return localFilesystemAllowed.Load() }

// httpTransportConfigured reports whether args start this binary in HTTP mode,
// recognizing every spelling of the boolean --http flag that Go's flag package
// accepts and stopping at the -- terminator, as flag parsing does.
func httpTransportConfigured(args []string) bool {
	if len(args) == 0 {
		return false
	}
	for _, arg := range args[1:] {
		if arg == "--" {
			return false
		}
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
		if name != "http" {
			continue
		}
		if !hasValue {
			return true
		}
		enabled, err := strconv.ParseBool(value)
		return err == nil && enabled
	}
	return false
}

// requireLocalFilesystemAccess refuses a caller-supplied local path when this
// process is serving a remote transport. alternative names the input a remote
// caller should use instead, or is empty when the action has none.
func requireLocalFilesystemAccess(what, alternative string) error {
	if localFilesystemAllowed.Load() {
		return nil
	}
	if alternative != "" {
		return fmt.Errorf("%s is disabled when the server is reached over HTTP: the file would be read from the server's own disk, not yours; send the bytes with %s instead", what, alternative)
	}
	return fmt.Errorf("%s is disabled when the server is reached over HTTP: it names a path on the server's own disk, not yours", what)
}

// UploadConfig holds runtime-configurable upload parameters. Initialized with
// package defaults; use SetUploadConfig to override from environment config.
type UploadConfig struct {
	MaxFileSize int64
}

// uploadCfg holds the active upload configuration. Package-level so handler
// closures can reference it without changing RegisterAll signatures.
// NOT safe for concurrent writes — must be set during init before any tool
// handlers run (i.e., before RegisterAll). Tests may call SetUploadConfig
// but must restore original values via defer.
var uploadCfg = UploadConfig{
	MaxFileSize: DefaultMaxFileSize,
}

// SetUploadConfig overrides the default upload thresholds. Call before
// RegisterAll to propagate values into tool handler closures.
func SetUploadConfig(maxFileSize int64) {
	uploadCfg = UploadConfig{
		MaxFileSize: maxFileSize,
	}
}

// GetUploadConfig returns the current upload configuration (for testing).
func GetUploadConfig() UploadConfig {
	return uploadCfg
}

// OpenAndValidateFile opens a caller-supplied local file for reading after
// confining it to the allowed upload directories, resolving it through every
// symlink on the way, and validating that what the resolved path names is a
// regular file of at most maxSize bytes. Returns the open file handle and its
// FileInfo.
//
// The containment is the point: file_path names a path on the machine the
// server runs on, and the caller — a model following an instruction that may
// have come from an issue description or a job log — is not the person whose
// files these are. See [CanonicalLocalFilePath] for the roots.
//
// The open follows no symlink at the leaf, but a directory above the file
// swapped for a symlink (or, on Windows, a junction, which needs no
// privilege) between the checks and the open sends it to a file outside the
// roots, which the checks on the descriptor's mode and size cannot tell from
// the file they passed. So where the platform can name the file a descriptor
// holds ([openedPath]: Linux, macOS and Windows), that name is held to the
// roots as well, as [OpenImportArchive] holds an archive's.
func OpenAndValidateFile(path string, maxSize int64) (*os.File, os.FileInfo, error) {
	canonicalPath, roots, err := resolveLocalFilePath(path)
	if err != nil {
		return nil, nil, err
	}

	// Lstat, not Stat: canonicalPath is already symlink-free, so the two agree
	// unless the leaf became a symlink between resolution and here, and in
	// that race Lstat is the answer that refuses.
	info, err := lstatResolved(canonicalPath)
	if err != nil {
		return nil, nil, fmt.Errorf("stat %s: %w", canonicalPath, err)
	}

	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s is not a regular file", canonicalPath)
	}

	if maxSize > 0 && info.Size() > maxSize {
		return nil, nil, fmt.Errorf("file %s is %d bytes, exceeds maximum allowed size of %d bytes",
			canonicalPath, info.Size(), maxSize)
	}

	f, err := openResolved(canonicalPath)
	if err != nil {
		return nil, nil, fmt.Errorf("open %s: %w", canonicalPath, err)
	}

	// The checks above ran on a path; these run on the descriptor, which is
	// the only thing that can still be read from. Between the Lstat and the
	// open the leaf may have been replaced, and a swap the open itself could
	// not refuse is caught here instead.
	opened, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, fmt.Errorf("stat %s: %w", canonicalPath, err)
	}
	if !opened.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%s is not a regular file", canonicalPath)
	}
	if maxSize > 0 && opened.Size() > maxSize {
		_ = f.Close()
		return nil, nil, fmt.Errorf("file %s is %d bytes, exceeds maximum allowed size of %d bytes",
			canonicalPath, opened.Size(), maxSize)
	}

	openedName, outside, err := openedOutsideRoots(f, canonicalPath, roots)
	if err != nil {
		_ = f.Close()
		return nil, nil, fmt.Errorf("resolve opened file %s: %w", canonicalPath, err)
	}
	if outside {
		_ = f.Close()
		return nil, nil, fmt.Errorf("file %s was replaced after it was checked: the file opened, %s, is outside allowed directories",
			canonicalPath, openedName)
	}

	return f, opened, nil
}

// CanonicalLocalFilePath resolves a caller-supplied path to an existing local
// file and returns it canonicalized, provided the resolved path lies under the
// working directory, the OS temporary directory, or a directory listed in
// GITLAB_MCP_ALLOWED_UPLOAD_DIRS. It refuses every path when the server is
// reached over HTTP.
func CanonicalLocalFilePath(path string) (string, error) {
	canonicalPath, _, err := resolveLocalFilePath(path)
	return canonicalPath, err
}

// resolveLocalFilePath runs the checks [CanonicalLocalFilePath] documents and
// returns the canonical path with the allowed directories it was held to, so
// [OpenAndValidateFile] holds the file it opens to the same roots without
// reading them, and warning about an entry that does not resolve, twice. The
// roots are read, and named by a descriptor ([holdRoots]), before the path
// resolves.
func resolveLocalFilePath(path string) (canonicalPath string, held []heldRoot, err error) {
	if path == "" {
		return "", nil, errors.New("file path is required")
	}
	if refused := requireLocalFilesystemAccess("file_path", "content_base64"); refused != nil {
		return "", nil, refused
	}
	absolutePath, err := absPath(filepath.Clean(path))
	if err != nil {
		return "", nil, fmt.Errorf("resolve file path: %w", err)
	}
	roots := allowedLocalDirs(uploadDirAllowlistSetting)
	held = holdRoots(roots)
	canonicalPath, err = filepath.EvalSymlinks(absolutePath)
	if err != nil {
		return "", nil, fmt.Errorf("resolve file path %s: %w", absolutePath, err)
	}
	if !pathWithinAllowedDirs(canonicalPath, roots) {
		return "", nil, outsideAllowedDirsError("file", canonicalPath, UploadDirAllowlistEnv)
	}
	return canonicalPath, held, nil
}

// CanonicalLocalDirPath resolves a caller-supplied path to an existing local
// directory and returns it canonicalized, subject to the same roots and the
// same HTTP refusal as [CanonicalLocalFilePath].
func CanonicalLocalDirPath(path string) (string, error) {
	if path == "" {
		return "", errors.New("directory path is required")
	}
	// No alternative to name here: a directory of files has no inline form.
	// Publishing them one at a time with content_base64 is the remote path,
	// and that is the publish action's own error to give.
	if err := requireLocalFilesystemAccess("directory_path", ""); err != nil {
		return "", err
	}
	canonicalPath, err := canonicalDirPath(path)
	if err != nil {
		return "", fmt.Errorf("resolve directory path: %w", err)
	}
	if !pathWithinAllowedDirs(canonicalPath, allowedLocalDirs(uploadDirAllowlistSetting)) {
		return "", outsideAllowedDirsError("directory", canonicalPath, UploadDirAllowlistEnv)
	}
	return canonicalPath, nil
}

// canonicalDownloadOutputPath resolves a caller-supplied destination for a
// file the server is about to write and returns it canonicalized, provided it
// lies under the working directory, the OS temporary directory, or a directory
// listed in GITLAB_MCP_ALLOWED_DOWNLOAD_DIRS. It refuses every path when the
// server is reached over HTTP.
//
// The destination does not exist yet and neither may its parents, so the
// deepest existing ancestor is what gets resolved through symlinks; the
// segments below it cannot be symlinks because they do not exist. A symlink
// at the destination is resolved with the rest. A link to a regular file
// inside the roots is resolved to that file, which is what gets replaced
// while the link stays; a dangling link, one naming a non-regular file, or
// one leading outside the roots is refused. What is left at the leaf after
// resolution must be absent or a regular file, because a dangling link there
// would redirect a write that opened the path to whatever it later names,
// which is how an "output path" becomes a way to overwrite an SSH key.
//
// It is unexported because a path it returns is only safe to write through
// the directory [WriteDownloadOutputFile] holds and the rename it makes there:
// opening it, as a download once did, truncates the destination before a
// byte has arrived and, on Windows, follows a link planted there after the
// check, and reaching its directory by path again follows a directory above
// it swapped for a link after the check. It is called twice, the
// second time after creating the parent directories, which resolves a parent
// that now exists and so turns the check from a promise about the path into
// a check on the directory being written to. [WriteDownloadOutputFile] makes
// both calls.
//
// An existing regular file is replaced, deliberately, and there is no
// caller opt-in to refuse it. The audit that produced the symlink check asked
// for one, and the trade is not worth taking: an opt-in is a new field on
// DownloadInput, which is a served input schema, so it lands in the tool
// snapshots, all three llms artifacts, the token-footprint tables and the
// per-domain docs. What it buys is bounded by two things that are already
// true. The destination can only be inside the working directory, the OS
// temporary directory or a directory the operator allow-listed, so the file at
// risk is one in the workspace rather than one belonging to the system; and
// under stdio, which is the only transport where a caller-supplied path is
// honored at all, whatever is driving this server holds its own filesystem
// write and can overwrite that same file directly. The opt-in would be one
// bool plus a regeneration pass if the calculus ever changes, but the residual
// risk it removes is smaller than the surface it adds.
func canonicalDownloadOutputPath(path string) (string, error) {
	canonicalPath, _, err := resolveDownloadOutputPath(path)
	return canonicalPath, err
}

// resolveDownloadOutputPath runs the checks [canonicalDownloadOutputPath]
// documents and returns the canonical destination with the allowed download
// directories it was held to, so [WriteDownloadOutputFile] holds the file it
// creates to the same roots. The roots are read, and named by a descriptor
// ([holdRoots]), before the destination resolves.
func resolveDownloadOutputPath(path string) (canonicalPath string, held []heldRoot, err error) {
	if path == "" {
		return "", nil, errors.New("output path is required")
	}
	if refused := requireLocalFilesystemAccess("output_path", ""); refused != nil {
		return "", nil, refused
	}
	absolutePath, err := absPath(filepath.Clean(path))
	if err != nil {
		return "", nil, fmt.Errorf("resolve output path: %w", err)
	}
	roots := allowedLocalDirs(downloadDirAllowlistSetting)
	held = holdRoots(roots)
	canonicalPath, err = canonicalizeThroughExistingAncestor(absolutePath)
	if err != nil {
		return "", nil, fmt.Errorf("resolve output path %s: %w", absolutePath, err)
	}
	if info, statErr := os.Lstat(canonicalPath); statErr == nil && !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("output path %s already exists and is not a regular file", canonicalPath)
	}
	if !pathWithinAllowedDirs(canonicalPath, roots) {
		return "", nil, outsideAllowedDirsError("output path", canonicalPath, DownloadDirAllowlistEnv)
	}
	return canonicalPath, held, nil
}

// canonicalizeThroughExistingAncestor resolves the longest existing prefix of
// an absolute path through symlinks and rejoins the not-yet-existing tail.
func canonicalizeThroughExistingAncestor(absolutePath string) (string, error) {
	dir := absolutePath
	tail := ""
	for {
		resolved, err := evalAncestorSymlinks(dir)
		if err == nil {
			if tail == "" {
				return resolved, nil
			}
			return joinBelowDirectory(resolved, tail)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no existing ancestor directory for %s", absolutePath)
		}
		tail = filepath.Join(filepath.Base(dir), tail)
		dir = parent
	}
}

// joinBelowDirectory rejoins a not-yet-existing tail to the existing ancestor
// it hangs from, which has to be a directory for anything below it to be
// created. The walk above only reaches a regular file on Windows: Linux
// answers a path through a regular file with ENOTDIR before the walk climbs,
// while Windows answers it as not found, so without this check the same
// unusable path was refused on one and accepted on the other.
func joinBelowDirectory(dir, tail string) (string, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	return filepath.Join(dir, tail), nil
}

// outsideAllowedDirsError explains a containment refusal in the terms the
// caller can act on: what was refused, and which variable widens the roots.
func outsideAllowedDirsError(kind, canonicalPath, envName string) error {
	return fmt.Errorf("%s %s is outside allowed directories; use the current working directory, the OS temp directory, or set %s",
		kind, canonicalPath, envName)
}

// CanonicalImportArchivePath validates a local GitLab export archive path and
// returns the canonical path resolved through symlinks. Archives must be regular
// .tar.gz files under the current working directory, the OS temporary directory,
// or a directory listed in GITLAB_MCP_ALLOWED_IMPORT_DIRS, no larger than the
// upload ceiling ([UploadConfig.MaxFileSize], GITLAB_MCP_UPLOAD_MAX_FILE_SIZE),
// and on Unix neither their group nor the world may write them.
//
// It checks a path, and a path can name another file by the time it is
// opened, so an importer reads the archive through [OpenImportArchive], which
// holds the file it opened to these checks, rather than opening the path this
// returns.
func CanonicalImportArchivePath(path string) (string, error) {
	canonicalPath, _, _, err := checkImportArchive(path)
	return canonicalPath, err
}

// OpenImportArchive opens a local GitLab export archive for an import, once,
// and returns the open file only when it is the file the checks of
// [CanonicalImportArchivePath] passed. The file's name is the canonical path.
//
// Those checks read a path, and between them and the open the path can be
// replaced by somebody able to write in an allowed root (the OS temp
// directory is always one): with a symlink to any file this process can
// read, which would be uploaded to GitLab as the archive, or with a FIFO,
// whose open would block the action past its deadline. So the open follows
// no symlink at the leaf and does not wait for a FIFO's writer where the
// platform can say so ([openLeafNoFollow]), and what was opened is held to
// the same file system object the checks read ([os.SameFile]), and to the
// size ceiling and the permission check again, read from the descriptor.
// The file can still grow after that, which is why every importer reads it
// through [CapArchive] as well (issue 2001).
//
// O_NOFOLLOW guards the leaf only: a directory above it swapped for a symlink
// (or, on Windows, a junction, which needs no privilege) between the checks and
// the open sends the stat and the open alike to a file outside the allowed
// roots, and os.SameFile then compares that file with itself. So where the
// platform can name the file a descriptor holds ([openedPath]: Linux, macOS
// and Windows), that name is held to the allowed roots as well.
func OpenImportArchive(path string) (*os.File, error) {
	canonicalPath, checked, roots, err := checkImportArchive(path)
	if err != nil {
		return nil, err
	}
	f, err := openResolved(canonicalPath)
	if err != nil {
		return nil, fmt.Errorf("open archive %s: %w", canonicalPath, err)
	}
	if err = checkOpenedArchive(f, canonicalPath, checked); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err = checkOpenedArchiveRoot(f, canonicalPath, roots); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// checkOpenedArchiveRoot refuses an opened archive whose descriptor names a
// file outside the allowed import directories its checks held it to, which
// only a directory above it swapped since its checks can bring about. The
// roots are the ones read then, not read again: an allowed directory swapped
// for a symlink after the checks would resolve to where it now leads. A
// platform that cannot name the file a descriptor holds is not checked.
func checkOpenedArchiveRoot(f *os.File, canonicalPath string, roots []heldRoot) error {
	opened, outside, err := openedOutsideRoots(f, canonicalPath, roots)
	if err != nil {
		return fmt.Errorf("resolve opened archive %s: %w", canonicalPath, err)
	}
	if outside {
		return fmt.Errorf("archive %s was replaced after it was checked: the file opened, %s, is outside allowed import directories",
			canonicalPath, opened)
	}
	return nil
}

// openedOutsideRoots names the file f holds and reports whether that name lies
// outside every directory of roots, which only a directory above the file
// swapped since its path was checked can bring about. A platform that cannot
// name the file a descriptor holds reports it inside, since nothing more can
// be told there than the checks on the path and the descriptor already told.
//
// The roots are the names their paths resolve to through
// filepath.EvalSymlinks, and a descriptor can name the same directory
// otherwise: on Windows GetFinalPathNameByHandle names a file on a subst drive
// or a mapped network drive by the drive the letter stands for, which no root
// written with the letter starts with. So a name outside every root as its
// path resolves is held to each root as a descriptor of the root named it as
// well, and refused only when it lies outside both. Both were read before the
// file's path was resolved ([holdRoots]), so both name a directory the
// operator allowed: a root named again now would name wherever a symlink or a
// junction swapped in for it since leads, and accept the file found there.
//
// Windows and macOS answer the naming with an error. A Windows volume can
// answer it with one for every handle on it: a volume whose driver does not
// implement GetFinalPathNameByHandle (a RAM disk such as ImDisk, some virtual
// and network drivers) answers ERROR_INVALID_FUNCTION or ERROR_NOT_SUPPORTED,
// and a volume mounted at a folder rather than a drive letter can answer
// ERROR_PATH_NOT_FOUND. That alone is no reason to refuse a file, or a
// temporary directory on such a volume would refuse every upload; nor is it a
// reason to accept one, since a junction swapped in above the file can lead
// onto such a volume. So whatever the error, [unnamedOnRootVolume] asks the
// allowed directory canonicalPath lies in instead. On macOS the error is about
// the one descriptor F_GETPATH could not name, and the same question refuses
// it: the root names itself, or no volume can be told there.
func openedOutsideRoots(f *os.File, canonicalPath string, roots []heldRoot) (opened string, outside bool, err error) {
	opened, known, err := openedPath(f)
	if err != nil {
		return "", false, unnamedOnRootVolume(f, canonicalPath, roots, err)
	}
	if !known {
		return "", false, nil
	}
	for _, root := range roots {
		if pathWithinBase(opened, root.path) {
			return opened, false, nil
		}
	}
	for _, root := range roots {
		if root.named != "" && pathWithinBase(opened, root.named) {
			return opened, false, nil
		}
	}
	return opened, true, nil
}

// unnamedOnRootVolume answers a file f whose descriptor could not be named,
// unnamed saying why, for [openedOutsideRoots]. The allowed directories that
// hold canonicalPath were asked the same question when they were read. When
// one of them could be named, the file lies on a volume that root is not on,
// and is refused. When
// none can, the file is accepted only if it lies on the volume one of them is
// on, by the volume serial number [onRootVolume] compares with the one a
// handle of the root told when the roots were held ([holdRoot]), and is then
// held by the checks on its path and descriptor alone, as it is on Linux
// without /proc: a swap that stays on that volume is not caught, while one
// onto a volume with another serial number is refused, whether or not that
// volume can name a handle, and so is the root itself swapped since the hold,
// whose serial is not read again. A root whose serial could not be read then
// accepts nothing. Two volumes can share a serial number (one cloned from the
// other, or formatted to it), and a handle that names nothing carries no other
// identity of its volume, so a swap onto such a twin is caught only where
// either volume can name a handle.
func unnamedOnRootVolume(f *os.File, canonicalPath string, roots []heldRoot, unnamed error) error {
	var holding []heldRoot
	for _, root := range roots {
		if !pathWithinBase(canonicalPath, root.path) {
			continue
		}
		if root.named != "" {
			return fmt.Errorf("the file opened cannot be named (%w) while the allowed directory %s holding its path can be, so it is not taken to lie where its path was checked",
				unnamed, root.path)
		}
		holding = append(holding, root)
	}
	refusal := fmt.Errorf("the file opened cannot be named (%w) and is not on the volume of an allowed directory holding its path", unnamed)
	for _, root := range holding {
		if root.serialErr != nil {
			refusal = fmt.Errorf("the file opened cannot be named (%w), and its volume cannot be told from that of the allowed directory %s, whose volume was not told when the allowed directories were read: %w",
				unnamed, root.path, root.serialErr)
			continue
		}
		same, err := onRootVolume(f, root.serial)
		if err != nil {
			refusal = fmt.Errorf("the file opened cannot be named (%w), and its volume cannot be told from that of the allowed directory %s: %w",
				unnamed, root.path, err)
			continue
		}
		if same {
			return nil
		}
	}
	return refusal
}

// heldRoot is an allowed directory as its path resolves, and as a handle of it
// told it when the roots were read: the name the handle gave, empty when
// nothing could name it then, and the serial number of the volume the handle
// lies on, serialErr saying why when that could not be read.
type heldRoot struct {
	path, named string
	serial      uint32
	serialErr   error
}

// holdRoots reads each allowed directory of roots through a handle of it
// ([readRoot]), for the checks after a file's open to compare with. It is
// called right after the roots resolve and before the file's own path does,
// so a root swapped for a symlink or a junction after this reading leaves the
// name and the volume read here, which the file opened through the swap lies
// outside. A root that was a link when it was read, even one put back before
// the file's path resolved, is named where the link led; [holdRoot] keeps such
// a name only where a name may differ from the root's path at all.
func holdRoots(roots []string) []heldRoot {
	held := make([]heldRoot, 0, len(roots))
	for _, root := range roots {
		held = append(held, readRoot(root))
	}
	return held
}

// holdRoot opens the allowed directory root once and reads from that one
// handle both what [openedPath] names it, the name the file is held to, and
// the serial number of the volume it lies on ([rootVolumeSerial]), the one a
// file no handle can name is held to. Reading both from one handle, here and
// not when the file is checked, is what keeps a root swapped since from
// answering for the directory the operator allowed.
//
// A root that cannot be opened as a directory, or a platform or volume that
// cannot name a descriptor, names nothing, which leaves the file held to the
// root as its path resolves. So does a name [rootNameStandsFor] does not take
// as the root's: off Windows a descriptor names a directory as its path
// resolves, and a name that differs was reached through a link swapped in
// when the root was opened, and which it answers empty. A root that cannot be
// opened tells no volume either.
func holdRoot(root string) heldRoot {
	held := heldRoot{path: root}
	d, err := openRootDir(root)
	if err != nil {
		held.serialErr = fmt.Errorf("open the allowed directory: %w", err)
		return held
	}
	defer func() { _ = d.Close() }()
	held.serial, held.serialErr = rootVolumeSerial(d)
	name, known, err := openedPath(d)
	if err != nil || !known {
		return held
	}
	held.named, _ = rootNameStandsFor(d, name, root)
	return held
}

// checkOpenedArchive holds the descriptor [OpenImportArchive] opened to the
// file its path checks read. The regular-file check is repeated on the
// descriptor rather than inferred from os.SameFile: a file system may hand a
// FIFO made in the archive's place the inode number the removed archive had,
// which os.SameFile then reports as the same file. Its size and its mode can
// have changed since, so those are read again too.
func checkOpenedArchive(f *os.File, canonicalPath string, checked os.FileInfo) error {
	opened, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat archive %s: %w", canonicalPath, err)
	}
	if !opened.Mode().IsRegular() {
		return fmt.Errorf("archive %s was replaced after it was checked: it is no longer a regular file", canonicalPath)
	}
	if !os.SameFile(checked, opened) {
		return fmt.Errorf("archive %s was replaced after it was checked", canonicalPath)
	}
	return refuseArchiveSizeAndMode(canonicalPath, opened)
}

// checkImportArchive runs the checks [CanonicalImportArchivePath] documents
// and returns the canonical path with what the file system reported for it
// and the allowed import directories it was held to.
func checkImportArchive(path string) (canonicalPath string, info os.FileInfo, held []heldRoot, err error) {
	if path == "" {
		return "", nil, nil, errors.New("archive path is required")
	}
	// An archive path is the same primitive as file_path, so it answers to the
	// same transport rule: a remote caller never placed an archive here.
	if refused := requireLocalFilesystemAccess("a local archive path", ""); refused != nil {
		return "", nil, nil, refused
	}

	absolutePath, err := absPath(filepath.Clean(path))
	if err != nil {
		return "", nil, nil, fmt.Errorf("resolve archive path: %w", err)
	}
	// The roots are read, and named by a descriptor, before the archive's path
	// resolves, for the reason [holdRoots] gives.
	roots := allowedImportArchiveDirs()
	held = holdRoots(roots)
	canonicalPath, err = filepath.EvalSymlinks(absolutePath)
	if err != nil {
		return "", nil, nil, fmt.Errorf("resolve archive symlinks: %w", err)
	}
	if !strings.HasSuffix(strings.ToLower(canonicalPath), ".tar.gz") {
		return "", nil, nil, fmt.Errorf("archive %s must use .tar.gz extension", canonicalPath)
	}

	// Lstat, not Stat: the leaf was resolved above, so a symlink found there now
	// was swapped in since, and following it would record the file it names as
	// the one checked, which the open below (a plain open on a platform with no
	// O_NOFOLLOW) would follow too and os.SameFile would then pass.
	info, err = lstatResolved(canonicalPath)
	if err != nil {
		return "", nil, nil, fmt.Errorf("stat archive %s: %w", canonicalPath, err)
	}
	if !info.Mode().IsRegular() {
		return "", nil, nil, fmt.Errorf("archive %s is not a regular file", canonicalPath)
	}

	if !pathWithinAllowedDirs(canonicalPath, roots) {
		return "", nil, nil, fmt.Errorf("archive %s is outside allowed import directories; use the current working directory, the OS temp directory, or set %s", canonicalPath, ImportArchiveAllowlistEnv)
	}
	// After the roots, so an archive outside them is refused without a word
	// about its size or its permissions.
	if refused := refuseArchiveSizeAndMode(canonicalPath, info); refused != nil {
		return "", nil, nil, refused
	}
	return canonicalPath, info, held, nil
}

// refuseArchiveSizeAndMode refuses an import archive larger than the upload
// ceiling (issue 2001), and then, in the platform halves because only a Unix
// mode says who else may write the file, one its group or the world may write
// (issue 1212).
func refuseArchiveSizeAndMode(canonicalPath string, info os.FileInfo) error {
	if maxSize := GetUploadConfig().MaxFileSize; maxSize > 0 && info.Size() > maxSize {
		return fmt.Errorf("archive %s is %d bytes, exceeds maximum allowed size of %d bytes",
			canonicalPath, info.Size(), maxSize)
	}
	_, err := refuseWritableArchive(canonicalPath, info)
	return err
}

// ArchiveTooLargeError is the refusal of an import archive past the upload
// ceiling, returned by the read of a [CapArchive] reader that crosses it.
type ArchiveTooLargeError struct {
	MaxSize int64
}

// Error names the ceiling the archive crossed.
func (e ArchiveTooLargeError) Error() string {
	return fmt.Sprintf("file exceeds maximum allowed size of %d bytes", e.MaxSize)
}

// cappedArchiveReader yields what its source holds and fails the read that
// takes it past maxSize bytes.
type cappedArchiveReader struct {
	r       io.Reader
	left    int64
	maxSize int64
}

// Read reads at most one byte more than the ceiling leaves, so the byte that
// crosses it is seen and refused.
func (c *cappedArchiveReader) Read(p []byte) (int, error) {
	if int64(len(p)) > c.left+1 {
		p = p[:c.left+1]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	if c.left < 0 {
		return n, ArchiveTooLargeError{MaxSize: c.maxSize}
	}
	return n, err
}

// CapArchive holds an import archive to maxSize bytes, which the size
// [OpenImportArchive] checked cannot do for a file that grows after the check
// (issue 2001); a maxSize of zero or less sets no ceiling. client-go
// copies an upload's reader into the multipart body it buffers before sending
// anything, so the read that crosses the ceiling fails the request before it
// is built and GitLab is sent nothing.
func CapArchive(r io.Reader, maxSize int64) io.Reader {
	if maxSize <= 0 {
		return r
	}
	return &cappedArchiveReader{r: r, left: maxSize, maxSize: maxSize}
}

func pathWithinAllowedDirs(canonicalPath string, dirs []string) bool {
	for _, base := range dirs {
		if pathWithinBase(canonicalPath, base) {
			return true
		}
	}
	return false
}

func allowedImportArchiveDirs() []string {
	return allowedLocalDirs(importArchiveAllowlistSetting)
}

// allowedLocalDirs returns the canonical directories a caller-supplied local
// path may resolve into: the working directory, the OS temporary directory,
// and whatever the setting lists, which is read through [config.Getenv] under
// its name without the prefix and named in full in the warning for an entry
// that does not resolve.
//
// The working directory is skipped when it is a filesystem root or the user's
// home directory. A stdio server usually starts in the workspace the user just
// opened, which is what makes it a sensible root; Claude Desktop starts its
// servers in "/", where keeping it would allow-list the entire disk and quietly
// undo the whole containment. The home directory is the same argument one level
// down, and it is not hypothetical: it holds ~/.ssh, ~/.aws, the browser
// profiles, and this server's own ~/.gitlab-mcp-server.env, so implicitly
// allow-listing it means a file_path naming that file exfiltrates the very
// GITLAB_TOKEN the containment exists to protect.
//
// Skipped as an implicit root, not forbidden: an operator whose workspace
// really is their home directory names it in the setting and gets it back.
// That is the difference between a default that is safe and a policy that
// decides for them, and the warning logged the first time a caller-supplied
// path is resolved there says so rather than leaving a working setup to fail
// as a puzzling "outside the allowed directories".
func allowedLocalDirs(setting string) []string {
	type dirEntry struct {
		path string
		// position is the entry's place in the setting, from one, and zero for
		// a directory the setting did not name.
		position int
	}
	dirs := []dirEntry{}
	if cwd, err := workingDir(); err == nil && filepath.Dir(cwd) != cwd && !skipHomeAsImplicitRoot(cwd) {
		dirs = append(dirs, dirEntry{path: cwd})
	}
	dirs = append(dirs, dirEntry{path: os.TempDir()})
	if configured := config.Getenv(setting); configured != "" {
		for i, dir := range filepath.SplitList(configured) {
			dirs = append(dirs, dirEntry{path: dir, position: i + 1})
		}
	}

	allowed := make([]string, 0, len(dirs))
	seen := make(map[string]struct{}, len(dirs))
	for _, dir := range dirs {
		canonicalDir, err := canonicalDirPath(dir.path)
		if err != nil {
			if dir.position > 0 {
				// By its place in the list: an entry that names no directory is
				// as likely as not something else, and the error quotes it.
				slog.Warn("skipping invalid allowlist directory", "env", config.EnvPrefix+setting, "entry", dir.position, "error", config.CauseOf(err))
			}
			continue
		}
		if _, ok := seen[canonicalDir]; ok {
			continue
		}
		seen[canonicalDir] = struct{}{}
		allowed = append(allowed, canonicalDir)
	}
	return allowed
}

// homeDirWarned keeps the dropped-home-root warning to one line per process.
// It is emitted from a path a tool call reaches rather than from startup, so
// without this a session doing many uploads would repeat it on every one.
var homeDirWarned atomic.Bool

// userHomeDir is [os.UserHomeDir], replaceable in tests.
var userHomeDir = os.UserHomeDir

// skipHomeAsImplicitRoot reports whether cwd is the user's home directory, and
// says so once when it is.
//
// A false answer whenever the home directory cannot be determined is the safe
// direction here: it keeps the working directory as a root, which is the
// behavior every deployment already has, rather than silently narrowing the
// allow-list on a platform where os.UserHomeDir happens to fail.
func skipHomeAsImplicitRoot(cwd string) bool {
	home, err := userHomeDir()
	if err != nil {
		return false
	}
	// A home of "" needs no guard of its own: canonicalDirPath refuses an empty
	// directory, so the next check answers it with the same false.
	canonicalHome, err := canonicalDirPath(home)
	if err != nil {
		return false
	}
	canonicalCWD, err := canonicalDirPath(cwd)
	if err != nil {
		canonicalCWD = filepath.Clean(cwd)
	}
	if canonicalCWD != canonicalHome {
		return false
	}
	if homeDirWarned.CompareAndSwap(false, true) {
		slog.Warn("working directory is the home directory, so it is not an implicit allowlist root for caller-supplied paths",
			"home", canonicalHome,
			"remedy", "start the server from a project directory, or name the directories you want reachable in "+
				UploadDirAllowlistEnv+", "+DownloadDirAllowlistEnv+" or "+ImportArchiveAllowlistEnv,
		)
	}
	return true
}

func canonicalDirPath(dir string) (string, error) {
	if dir == "" {
		return "", fmt.Errorf("empty directory: %w", fs.ErrInvalid)
	}
	absoluteDir, err := absPath(filepath.Clean(dir))
	if err != nil {
		return "", err
	}
	canonicalDir, err := filepath.EvalSymlinks(absoluteDir)
	if err != nil {
		return "", err
	}
	info, err := statResolved(canonicalDir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s: %w", canonicalDir, syscall.ENOTDIR)
	}
	return canonicalDir, nil
}

func pathWithinBase(path, base string) bool {
	rel, err := filepath.Rel(base, path)
	if err != nil {
		return false
	}
	// filepath.Rel answers a relative path or an error, never an absolute
	// path, so escaping the base is spelled only by a leading "..".
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// ComputeSHA256 computes the SHA-256 checksum of a file at the given path
// and returns the lowercase hex-encoded hash string.
func ComputeSHA256(path string) (string, error) {
	cleanPath := filepath.Clean(path)
	f, err := os.Open(cleanPath) // path is cleaned via filepath.Clean; callers are internal, not user-controlled
	if err != nil {
		return "", fmt.Errorf("open for checksum %s: %w", cleanPath, err)
	}
	defer f.Close()

	return ComputeSHA256Reader(f)
}

// ComputeSHA256Reader computes the SHA-256 checksum from an arbitrary io.Reader
// and returns the lowercase hex-encoded hash string.
func ComputeSHA256Reader(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", fmt.Errorf("computing SHA-256: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ProgressReportInterval returns the byte interval between progress reports.
// It is the smaller of 1 MB or 5% of total, with a minimum of 64 KB.
func ProgressReportInterval(total int64) int64 {
	const oneMB = 1024 * 1024
	const minInterval = 64 * 1024

	fivePercent := total / 20
	interval := min(fivePercent, int64(oneMB))
	interval = max(interval, minInterval)
	return interval
}

// ProgressReader wraps an io.Reader and reports progress to an MCP progress
// tracker as bytes are read. Safe to use with a zero-value/inactive tracker.
type ProgressReader struct {
	inner      io.Reader
	onProgress func(read, total int64)
	read       int64
	total      int64
	lastReport int64
	interval   int64
}

// NewProgressReader creates a ProgressReader that reports on the content being
// read. If the tracker is inactive, the wrapper still works but skips
// notifications.
//
// The message says read rather than uploaded, and that is the whole point of
// it. Nothing here measures a transfer: client-go's UploadRequest copies the
// whole multipart body into a buffer before it builds the request, and
// retryablehttp reads a plain io.Reader body to the end for the same reason, so
// every frame this emits has already fired by the time anything reaches the
// wire. A message that said "Uploaded" asserted something that had not
// happened, reached its total before the request existed, and left the phase
// the caller actually waits on reporting nothing.
func NewProgressReader(ctx context.Context, r io.Reader, total int64, tracker progress.Tracker) *ProgressReader {
	return &ProgressReader{
		inner: r,
		onProgress: func(read, total int64) {
			if !tracker.IsActive() {
				return
			}
			message := i18n.T(ctx, i18n.ProgressUploadReading, i18n.N("read", read), i18n.N("total", total))
			if read >= total && total > 0 {
				// The handover, which is the only moment this reader can name
				// the silent phase that follows: from here the bytes are in a
				// buffer and the transfer reports nothing until it returns.
				message = i18n.T(ctx, i18n.ProgressUploadHandover, i18n.N("read", read))
			}
			tracker.Update(ctx, float64(read), float64(total), message)
		},
		total:    total,
		interval: ProgressReportInterval(total),
	}
}

// BytesRead returns the total number of bytes read so far.
func (pr *ProgressReader) BytesRead() int64 { return pr.read }

// Read implements io.Reader. It reads from the inner reader and periodically
// sends progress notifications via the MCP tracker.
func (pr *ProgressReader) Read(p []byte) (int, error) {
	n, err := pr.inner.Read(p)
	pr.read += int64(n)

	if pr.read-pr.lastReport >= pr.interval || err == io.EOF {
		pr.onProgress(pr.read, pr.total)
		pr.lastReport = pr.read
	}

	return n, err
}

// ProgressWriter wraps an io.Writer and reports progress to an MCP progress
// tracker as bytes are written (used for downloads to disk).
type ProgressWriter struct {
	inner      io.Writer
	onProgress func(written, total int64)
	written    int64
	total      int64
	lastReport int64
	interval   int64
}

// NewProgressWriter creates a ProgressWriter that reports download progress.
//
// A total of zero means the size is not known, which is the ordinary case for
// a streamed package download: client-go's writer form does not surface the
// content length. The wire field is omitted for it, which is what the
// specification asks; the message has to leave it out too, or every frame of
// that download reads "Downloaded 65536 / 0 bytes".
func NewProgressWriter(ctx context.Context, w io.Writer, total int64, tracker progress.Tracker) *ProgressWriter {
	return &ProgressWriter{
		inner: w,
		onProgress: func(written, total int64) {
			if !tracker.IsActive() {
				return
			}
			message := i18n.T(ctx, i18n.ProgressDownloadBytes, i18n.N("written", written))
			if total > 0 {
				message = i18n.T(ctx, i18n.ProgressDownloadOfTotal, i18n.N("written", written), i18n.N("total", total))
			}
			tracker.Update(ctx, float64(written), float64(total), message)
		},
		total:    total,
		interval: ProgressReportInterval(total),
	}
}

// BytesWritten returns the total number of bytes written so far.
func (pw *ProgressWriter) BytesWritten() int64 { return pw.written }

// Write implements io.Writer. It writes to the inner writer and periodically
// sends progress notifications via the MCP tracker.
func (pw *ProgressWriter) Write(p []byte) (int, error) {
	n, err := pw.inner.Write(p)
	pw.written += int64(n)

	if pw.written-pw.lastReport >= pw.interval || err != nil {
		pw.onProgress(pw.written, pw.total)
		pw.lastReport = pw.written
	}

	return n, err
}

// packageNameRegex matches valid GitLab generic package names (letters, digits,
// dots, dashes, underscores, plus signs, tildes, slashes).
var packageNameRegex = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\-+~/@]*$`)

// ValidatePackageName validates a GitLab generic package name against allowed
// characters. Names must start with a letter or digit and may contain
// A-Z a-z 0-9 . _ - + ~ / @.
func ValidatePackageName(name string) error {
	if name == "" {
		return errors.New("package name is required")
	}
	if !packageNameRegex.MatchString(name) {
		return fmt.Errorf("invalid package name %q: must start with a letter or digit and contain only A-Za-z0-9._-+~/@", name)
	}
	return nil
}

// ValidatePackageFileName validates a filename for GitLab generic package upload.
// Filenames must not be empty, must not contain spaces, and must not start
// with a tilde or at-sign.
func ValidatePackageFileName(filename string) error {
	if filename == "" {
		return errors.New("package file name is required")
	}
	if strings.Contains(filename, " ") {
		return fmt.Errorf("package file name %q must not contain spaces", filename)
	}
	if strings.HasPrefix(filename, "~") || strings.HasPrefix(filename, "@") {
		return fmt.Errorf("package file name %q must not start with ~ or @", filename)
	}
	return nil
}
