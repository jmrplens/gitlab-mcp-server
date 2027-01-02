// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// file_utils_test.go contains unit tests for shared file utility functions
// including file validation, SHA-256 checksum computation, progress tracking,
// and package name validation.
package toolutil

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/progress"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestOpenAndValidateFile_RegularFile verifies that a regular file is accepted.
func TestOpenAndValidateFile_RegularFile(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "test.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	f, info, err := OpenAndValidateFile(path, 1024)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer f.Close()

	if info.Size() != 5 {
		t.Errorf("expected size 5, got %d", info.Size())
	}
}

// TestOpenAndValidateFile_Directory verifies directories are rejected.
func TestOpenAndValidateFile_Directory(t *testing.T) {
	tmp := t.TempDir()

	_, _, err := OpenAndValidateFile(tmp, 1024)
	if err == nil {
		t.Fatal("expected error for directory, got nil")
	}
	if !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("expected 'not a regular file' error, got: %v", err)
	}
}

// TestOpenAndValidateFile_NotFound verifies missing files return an error.
func TestOpenAndValidateFile_NotFound(t *testing.T) {
	_, _, err := OpenAndValidateFile("/nonexistent/path/file.txt", 1024)
	if err == nil {
		t.Fatal("expected error for missing file, got nil")
	}
}

// TestOpenAndValidateFile_TooLarge verifies files exceeding maxSize are rejected.
func TestOpenAndValidateFile_TooLarge(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "large.bin")
	if err := os.WriteFile(path, make([]byte, 2048), 0o600); err != nil {
		t.Fatal(err)
	}

	_, _, err := OpenAndValidateFile(path, 1024)
	if err == nil {
		t.Fatal("expected error for too-large file, got nil")
	}
	if !strings.Contains(err.Error(), "exceeds maximum") {
		t.Errorf("expected 'exceeds maximum' error, got: %v", err)
	}
}

// TestOpenAndValidateFile_ExactlyMaxSize_Accepted verifies that a file of
// exactly the configured size is opened rather than refused: the limit is a
// maximum, and both checks that enforce it — the one on the path before the
// open and the one on the descriptor after it — have to agree about that, or a
// deployment configured to allow 2 GB refuses the 2 GB upload it was told to
// allow.
func TestOpenAndValidateFile_ExactlyMaxSize_Accepted(t *testing.T) {
	const maxSize = 1024
	path := filepath.Join(t.TempDir(), "exact.bin")
	if err := os.WriteFile(path, make([]byte, maxSize), 0o600); err != nil {
		t.Fatal(err)
	}

	f, info, err := OpenAndValidateFile(path, maxSize)
	if err != nil {
		t.Fatalf("OpenAndValidateFile() error = %v, want a file of exactly the limit accepted", err)
	}
	defer f.Close()
	if info.Size() != maxSize {
		t.Errorf("info.Size() = %d, want %d", info.Size(), maxSize)
	}
}

// TestOpenAndValidateFile_EmptyPath verifies empty path is rejected.
func TestOpenAndValidateFile_EmptyPath(t *testing.T) {
	_, _, err := OpenAndValidateFile("", 1024)
	if err == nil {
		t.Fatal("expected error for empty path, got nil")
	}
	if !strings.Contains(err.Error(), "file path is required") {
		t.Errorf("expected 'file path is required' error, got: %v", err)
	}
}

// TestOpenAndValidateFile_ZeroMaxSize verifies maxSize=0 skips size check.
func TestOpenAndValidateFile_ZeroMaxSize(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "any.bin")
	if err := os.WriteFile(path, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}

	f, _, err := OpenAndValidateFile(path, 0)
	if err != nil {
		t.Fatalf("unexpected error with maxSize=0: %v", err)
	}
	f.Close()
}

// TestCanonicalImportArchivePath_TempArchive verifies that a canonical .tar.gz
// archive under the OS temp directory is accepted.
func TestCanonicalImportArchivePath_TempArchive(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "project-export.tar.gz")
	if err := os.WriteFile(path, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("EvalSymlinks(%q): %v", path, err)
	}

	got, err := CanonicalImportArchivePath(path)
	if err != nil {
		t.Fatalf("CanonicalImportArchivePath() error: %v", err)
	}
	if got != want {
		t.Fatalf("canonical path = %q, want %q", got, want)
	}
}

// TestCanonicalImportArchivePath_RejectsWrongExtension verifies local import
// archives are constrained to GitLab export archive filenames.
func TestCanonicalImportArchivePath_RejectsWrongExtension(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "project-export.zip")
	if err := os.WriteFile(path, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := CanonicalImportArchivePath(path)
	if err == nil {
		t.Fatal("expected extension validation error")
	}
	if !strings.Contains(err.Error(), ".tar.gz") {
		t.Fatalf("error = %v, want .tar.gz mention", err)
	}
}

// TestCanonicalImportArchivePath_RejectsSymlinkEscape verifies that a symlink
// inside an allowed directory cannot point to an archive outside that directory.
func TestCanonicalImportArchivePath_RejectsSymlinkEscape(t *testing.T) {
	allowed := t.TempDir()
	outside := t.TempDir()
	testutil.IsolateTempDir(t, allowed)
	t.Chdir(allowed)

	target := filepath.Join(outside, "project-export.tar.gz")
	if err := os.WriteFile(target, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(allowed, "linked-export.tar.gz")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	_, err := CanonicalImportArchivePath(link)
	if err == nil {
		t.Fatal("expected symlink escape validation error")
	}
	if !strings.Contains(err.Error(), "outside allowed import directories") {
		t.Fatalf("error = %v, want allowed-directory mention", err)
	}
}

// TestCanonicalImportArchivePath_AllowsConfiguredDirectory verifies that
// GITLAB_MCP_ALLOWED_IMPORT_DIRS extends the allowed local archive roots.
func TestCanonicalImportArchivePath_AllowsConfiguredDirectory(t *testing.T) {
	cwd := t.TempDir()
	configured := t.TempDir()
	testutil.IsolateTempDir(t, t.TempDir())
	t.Setenv(ImportArchiveAllowlistEnv, configured)
	t.Chdir(cwd)

	path := filepath.Join(configured, "project-export.tar.gz")
	if err := os.WriteFile(path, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("EvalSymlinks(%q): %v", path, err)
	}

	got, err := CanonicalImportArchivePath(path)
	if err != nil {
		t.Fatalf("CanonicalImportArchivePath() error: %v", err)
	}
	if got != want {
		t.Fatalf("canonical path = %q, want %q", got, want)
	}
}

// TestCanonicalImportArchivePath_RejectsInvalidInputs verifies archive path
// validation branches before allowlist checks.
func TestCanonicalImportArchivePath_RejectsInvalidInputs(t *testing.T) {
	t.Run("empty path", func(t *testing.T) {
		_, err := CanonicalImportArchivePath("")
		if err == nil || !strings.Contains(err.Error(), "archive path is required") {
			t.Fatalf("error = %v, want required path error", err)
		}
	})

	t.Run("missing path", func(t *testing.T) {
		_, err := CanonicalImportArchivePath(filepath.Join(t.TempDir(), "missing.tar.gz"))
		if err == nil || !strings.Contains(err.Error(), "resolve archive symlinks") {
			t.Fatalf("error = %v, want symlink resolution error", err)
		}
	})

	t.Run("directory archive", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "project-export.tar.gz")
		if err := os.Mkdir(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		_, err := CanonicalImportArchivePath(dir)
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("error = %v, want regular-file validation error", err)
		}
	})
}

// TestCanonicalImportArchivePath_UploadCeiling_RefusesAnArchiveOverIt holds a
// local import archive to the upload ceiling (issue 2001), which every
// importer resolves its path through: one byte over it is refused naming
// both sizes, an archive at it is accepted, and a ceiling of zero sets none.
func TestCanonicalImportArchivePath_UploadCeiling_RefusesAnArchiveOverIt(t *testing.T) {
	original := GetUploadConfig()
	t.Cleanup(func() { SetUploadConfig(original.MaxFileSize) })
	tests := []struct {
		name    string
		ceiling int64
		content string
		wantErr string
	}{
		{name: "one byte over", ceiling: 4, content: "12345", wantErr: "is 5 bytes, exceeds maximum allowed size of 4 bytes"},
		{name: "at the ceiling", ceiling: 4, content: "1234"},
		{name: "no ceiling", ceiling: 0, content: "123456789"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			SetUploadConfig(tt.ceiling)
			path := filepath.Join(t.TempDir(), "project-export.tar.gz")
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := CanonicalImportArchivePath(path)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want one naming %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got == "" {
				t.Fatalf("CanonicalImportArchivePath() = %q, %v; want the archive accepted", got, err)
			}
		})
	}
	t.Run("outside the roots, the roots are named and not the size", func(t *testing.T) {
		SetUploadConfig(4)
		allowed := t.TempDir()
		outside := t.TempDir()
		testutil.IsolateTempDir(t, allowed)
		t.Chdir(allowed)
		path := filepath.Join(outside, "project-export.tar.gz")
		if err := os.WriteFile(path, []byte("12345"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := CanonicalImportArchivePath(path)
		if err == nil || !strings.Contains(err.Error(), "outside allowed import directories") || strings.Contains(err.Error(), "bytes") {
			t.Fatalf("error = %v, want the roots refusal alone", err)
		}
	})
}

// TestCapArchive_ReadsUnderTheCeiling holds the capped archive to the whole
// content when no ceiling is set or the content fits, to a refusal past one
// however small the reads, typed so an importer can tell it from any other
// failure of the request it builds, and to the read error of a source that
// fails, which is not that refusal.
func TestCapArchive_ReadsUnderTheCeiling(t *testing.T) {
	const overErr = "file exceeds maximum allowed size of 4 bytes"
	tests := []struct {
		name    string
		r       io.Reader
		max     int64
		want    string
		wantErr string
	}{
		{name: "no ceiling", r: strings.NewReader("123456"), max: 0, want: "123456"},
		{name: "at the ceiling", r: strings.NewReader("1234"), max: 4, want: "1234"},
		{name: "at the ceiling, one byte per read", r: iotest.OneByteReader(strings.NewReader("1234")), max: 4, want: "1234"},
		{name: "under a ceiling larger than a read", r: strings.NewReader("123456"), max: 1 << 20, want: "123456"},
		{name: "over the ceiling", r: strings.NewReader("12345"), max: 4, wantErr: overErr},
		{name: "over the ceiling, one byte per read", r: iotest.OneByteReader(strings.NewReader("12345")), max: 4, wantErr: overErr},
		{name: "a failing source under a ceiling", r: iotest.ErrReader(errors.New("disk gone")), max: 4, wantErr: "disk gone"},
		{name: "a failing source with no ceiling", r: iotest.ErrReader(errors.New("disk gone")), max: 0, wantErr: "disk gone"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := io.ReadAll(CapArchive(tt.r, tt.max))
			if tt.wantErr == "" {
				if err != nil || string(got) != tt.want {
					t.Fatalf("CapArchive() = %q, %v; want %q", got, err, tt.want)
				}
				return
			}
			if err == nil || err.Error() != tt.wantErr {
				t.Fatalf("CapArchive() error = %v, want %q", err, tt.wantErr)
			}
			var tooLarge ArchiveTooLargeError
			typed := errors.As(err, &tooLarge)
			if typed != (tt.wantErr == overErr) || (typed && tooLarge.MaxSize != tt.max) {
				t.Fatalf("CapArchive() error = %#v; want it typed as the ceiling's refusal only past the ceiling", err)
			}
		})
	}
}

// TestCapArchive_BufferTheCeilingFills_IsFilledAndNotPassed verifies that a
// caller whose buffer holds exactly what the ceiling leaves is handed that
// many bytes: the byte read past the ceiling to refuse it is asked for only
// where the caller's own buffer has room for it.
func TestCapArchive_BufferTheCeilingFills_IsFilledAndNotPassed(t *testing.T) {
	buffer := make([]byte, 4)
	capped := CapArchive(strings.NewReader("12345"), int64(len(buffer)))
	if n, err := capped.Read(buffer); n != len(buffer) || err != nil || string(buffer) != "1234" {
		t.Fatalf("Read() = %d, %v with %q; want the four bytes under the ceiling", n, err, buffer)
	}
	var tooLarge ArchiveTooLargeError
	if _, err := capped.Read(buffer); !errors.As(err, &tooLarge) {
		t.Errorf("the next Read() error = %v, want the ceiling's refusal", err)
	}
}

// TestCanonicalImportArchivePath_RejectsUnsafePermissions verifies import
// archives cannot be group- or world-writable on Unix-like systems.
func TestCanonicalImportArchivePath_RejectsUnsafePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits are not enforced on Windows")
	}
	path := filepath.Join(t.TempDir(), "project-export.tar.gz")
	if err := os.WriteFile(path, []byte("archive"), 0o666); err != nil { //nolint:gosec // Intentionally creates unsafe permissions for validation coverage.
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o666); err != nil { //nolint:gosec // Intentionally creates unsafe permissions for validation coverage.
		t.Fatal(err)
	}

	_, err := CanonicalImportArchivePath(path)
	if err == nil || !strings.Contains(err.Error(), "group/world-writable") {
		t.Fatalf("error = %v, want unsafe permissions error", err)
	}
}

// TestAllowedImportArchiveDirs_SkipsInvalidConfiguredDirectory verifies invalid
// allowlist entries are ignored while valid roots remain available.
func TestAllowedImportArchiveDirs_SkipsInvalidConfiguredDirectory(t *testing.T) {
	base := t.TempDir()
	invalid := filepath.Join(base, "not-a-directory")
	if err := os.WriteFile(invalid, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(ImportArchiveAllowlistEnv, invalid)

	allowed := allowedImportArchiveDirs()
	for _, dir := range allowed {
		if dir == invalid {
			t.Fatalf("allowedImportArchiveDirs() included invalid configured file %q", invalid)
		}
	}
}

// TestAllowedLocalDirs_AnEntryThatIsNoDirectory_IsNamedByItsPlace verifies
// that an entry the allow-list skips is reported by its place in the setting
// and its reason, and never by what was written there.
func TestAllowedLocalDirs_AnEntryThatIsNoDirectory_IsNamedByItsPlace(t *testing.T) {
	const pasted = "FAKEfakeFAKEfake0001"
	base := t.TempDir()
	file := filepath.Join(base, "file-"+pasted)
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	list := strings.Join([]string{base, pasted, file}, string(filepath.ListSeparator))
	t.Setenv(UploadDirAllowlistEnv, list)

	var logged bytes.Buffer
	original := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(original) })

	allowedLocalDirs(uploadDirAllowlistSetting)

	if want := "env=" + UploadDirAllowlistEnv + " entry=2 "; !strings.Contains(logged.String(), want) {
		t.Errorf("the warnings do not carry %q:\n%s", want, logged.String())
	}
	if want := "entry=3 error=\"not a directory\""; !strings.Contains(logged.String(), want) {
		t.Errorf("the warnings do not carry %q:\n%s", want, logged.String())
	}
	if strings.Contains(logged.String(), pasted) {
		t.Errorf("a warning quotes the entry:\n%s", logged.String())
	}
}

// TestAllowlistSettings_AreTheVariablesTheRefusalsName holds each allow-list's
// name on the configuration package's list, which is what allowedLocalDirs
// reads and what its warning names with the prefix, to the full name a
// refusal tells an operator to set (issue 957): two spellings of one
// variable that could drift apart, so that a refusal would ask for a
// variable nothing reads.
func TestAllowlistSettings_AreTheVariablesTheRefusalsName(t *testing.T) {
	for setting, env := range map[string]string{
		uploadDirAllowlistSetting:     UploadDirAllowlistEnv,
		downloadDirAllowlistSetting:   DownloadDirAllowlistEnv,
		importArchiveAllowlistSetting: ImportArchiveAllowlistEnv,
	} {
		t.Run(setting, func(t *testing.T) {
			if config.EnvPrefix+setting != env {
				t.Errorf("%s with the prefix is %s, but the refusals name %s", setting, config.EnvPrefix+setting, env)
			}
			if !slices.Contains(config.PrefixedEnvNames(), setting) {
				t.Errorf("%s is not on the configuration package's list, so config.Getenv reads it bare", setting)
			}
		})
	}
}

// TestCanonicalDirPath_RejectsInvalidDirectories covers direct directory
// canonicalization errors used by import-archive allowlisting.
func TestCanonicalDirPath_RejectsInvalidDirectories(t *testing.T) {
	if _, err := canonicalDirPath(""); err == nil {
		t.Fatal("canonicalDirPath(empty) error = nil, want error")
	}
	if _, err := canonicalDirPath(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("canonicalDirPath(missing) error = nil, want error")
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := canonicalDirPath(file)
	if err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("canonicalDirPath(file) error = %v, want not-a-directory", err)
	}
	if !errors.Is(err, config.ErrNotADirectory) || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("canonicalDirPath(file) error = %v: is ErrNotADirectory %v, is ErrNotExist %v; want a file that is there refused as no directory",
			err, errors.Is(err, config.ErrNotADirectory), errors.Is(err, fs.ErrNotExist))
	}
	// The reason is the operating system's number on no platform: ENOTDIR is
	// ERROR_PATH_NOT_FOUND on Windows, whose text says the path is not there
	// and which answers errors.Is for fs.ErrNotExist.
	if errno, isErrno := errors.AsType[syscall.Errno](err); isErrno {
		t.Errorf("canonicalDirPath(file) error carries the system error %d (%v), whose text and meaning differ by platform", uintptr(errno), errno)
	}
}

// TestPathWithinBase verifies direct allowlist path containment checks for
// the base directory itself, child paths, and sibling escapes.
func TestPathWithinBase(t *testing.T) {
	base := t.TempDir()
	child := filepath.Join(base, "nested", "archive.tar.gz")
	sibling := filepath.Join(filepath.Dir(base), filepath.Base(base)+"-sibling", "archive.tar.gz")

	if !pathWithinBase(base, base) {
		t.Fatal("pathWithinBase(base, base) = false, want true")
	}
	if !pathWithinBase(child, base) {
		t.Fatal("pathWithinBase(child, base) = false, want true")
	}
	if pathWithinBase(sibling, base) {
		t.Fatal("pathWithinBase(sibling, base) = true, want false")
	}
	if pathWithinBase(filepath.Dir(base), base) {
		t.Fatal("pathWithinBase(parent, base) = true, want false")
	}
}

// TestComputeSHA256_KnownHash verifies a known content produces the expected SHA-256.
func TestComputeSHA256_KnownHash(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "known.txt")
	content := []byte("Hello, World!")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}

	h := sha256.Sum256(content)
	expected := hex.EncodeToString(h[:])

	got, err := ComputeSHA256(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != expected {
		t.Errorf("expected %s, got %s", expected, got)
	}
}

// TestComputeSHA256_EmptyFile verifies SHA-256 of an empty file.
func TestComputeSHA256_EmptyFile(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "empty.bin")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := ComputeSHA256(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if got != expected {
		t.Errorf("expected empty hash %s, got %s", expected, got)
	}
}

// TestComputeSHA256Reader_FromBytes verifies checksum from a byte reader.
func TestComputeSHA256Reader_FromBytes(t *testing.T) {
	data := []byte("test data for checksum")
	h := sha256.Sum256(data)
	expected := hex.EncodeToString(h[:])

	got, err := ComputeSHA256Reader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != expected {
		t.Errorf("expected %s, got %s", expected, got)
	}
}

// TestProgressReader_ReportsProgress verifies the progress reader counts bytes
// and calls the progress tracker.
func TestProgressReader_ReportsProgress(t *testing.T) {
	data := make([]byte, 256*1024) // 256 KB
	for i := range data {
		data[i] = byte(i % 256)
	}

	tracker := progress.Tracker{} // inactive tracker — no-op
	pr := NewProgressReader(context.Background(), bytes.NewReader(data), int64(len(data)), tracker)

	buf := make([]byte, 32*1024)
	var totalRead int64
	for {
		n, err := pr.Read(buf)
		totalRead += int64(n)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("unexpected read error: %v", err)
		}
	}

	if totalRead != int64(len(data)) {
		t.Errorf("expected to read %d bytes, got %d", len(data), totalRead)
	}
	if pr.BytesRead() != int64(len(data)) {
		t.Errorf("progressReader.BytesRead() = %d, want %d", pr.BytesRead(), len(data))
	}
}

// TestProgressWriter_ReportsProgress verifies the progress writer counts bytes.
func TestProgressWriter_ReportsProgress(t *testing.T) {
	var buf bytes.Buffer
	data := []byte("some download data for writer test")

	tracker := progress.Tracker{} // inactive tracker
	pw := NewProgressWriter(context.Background(), &buf, int64(len(data)), tracker)

	n, err := pw.Write(data)
	if err != nil {
		t.Fatalf("unexpected write error: %v", err)
	}
	if n != len(data) {
		t.Errorf("expected to write %d bytes, got %d", len(data), n)
	}
	if pw.BytesWritten() != int64(len(data)) {
		t.Errorf("progressWriter.BytesWritten() = %d, want %d", pw.BytesWritten(), len(data))
	}
	if buf.String() != string(data) {
		t.Error("written content does not match input")
	}
}

// progressReport records one notification a progress wrapper sent, so a test
// can assert which reads and writes reported and which stayed quiet.
type progressReport struct {
	done  int64
	total int64
}

// TestProgressReader_ReportsAtTheIntervalAndAtEOF verifies when a
// [ProgressReader] notifies and when it says nothing: a read that has not
// advanced a whole interval since the last notification is silent, a read that
// lands exactly on the interval reports, a small read after one does not report
// again, and the final read that returns io.EOF flushes the tail.
//
// Both halves matter to the client. Without the interval a large upload
// notifies on every buffer the copy loop fills; without the EOF flush the last
// notification is the last multiple of the interval, so a transfer that
// finished is shown stopped short of its total.
//
// The sink is replaced rather than driven through a real MCP session because
// what is under test is the schedule, not the notification plumbing: an
// inactive tracker drops every update, so the scheduling decisions were
// invisible through the constructor's own callback.
func TestProgressReader_ReportsAtTheIntervalAndAtEOF(t *testing.T) {
	const total = int64(65556) // small enough that the interval is the 64 KB floor
	const interval = int64(64 * 1024)

	source := bytes.NewReader(bytes.Repeat([]byte("x"), int(total)))
	pr := NewProgressReader(context.Background(), source, total, progress.Tracker{})
	var reports []progressReport
	pr.onProgress = func(read, reportedTotal int64) {
		reports = append(reports, progressReport{done: read, total: reportedTotal})
	}
	if pr.interval != interval {
		t.Fatalf("interval = %d, want the %d floor", pr.interval, interval)
	}

	read := func(n int64) {
		t.Helper()
		got, err := pr.Read(make([]byte, n))
		if int64(got) != n || err != nil {
			t.Fatalf("Read(%d) = %d, %v; want %d, nil", n, got, err, n)
		}
	}

	read(100)
	if len(reports) != 0 {
		t.Fatalf("reports after 100 bytes = %v, want none before the interval of %d", reports, interval)
	}

	read(interval - 100)
	if len(reports) != 1 || reports[0].done != interval || reports[0].total != total {
		t.Fatalf("reports at exactly the interval = %v, want one {%d %d}", reports, interval, total)
	}

	read(10)
	if len(reports) != 1 {
		t.Fatalf("reports after a further 10 bytes = %v, want still one: the interval runs from the last report", reports)
	}

	tail, err := io.ReadAll(pr)
	if err != nil {
		t.Fatalf("io.ReadAll() error = %v, want nil", err)
	}
	if int64(len(tail)) != total-interval-10 {
		t.Fatalf("tail = %d bytes, want %d", len(tail), total-interval-10)
	}
	if len(reports) != 2 || reports[1].done != total {
		t.Errorf("reports after EOF = %v, want a final flush of %d", reports, total)
	}
}

// TestProgressWriter_ReportsAtTheIntervalAndOnFailure verifies the writer's
// schedule and its failure flush: a write that has not advanced a whole
// interval is silent, one that lands exactly on the interval reports, a small
// write after it does not report again, and a write that fails reports what
// reached the destination before the error.
//
// The failure flush is what tells the client where a download stopped; the
// interval is what keeps a large one from notifying on every chunk.
func TestProgressWriter_ReportsAtTheIntervalAndOnFailure(t *testing.T) {
	const total = int64(65556)
	const interval = int64(64 * 1024)

	var sink bytes.Buffer
	pw := NewProgressWriter(context.Background(), &sink, total, progress.Tracker{})
	var reports []progressReport
	pw.onProgress = func(written, reportedTotal int64) {
		reports = append(reports, progressReport{done: written, total: reportedTotal})
	}
	if pw.interval != interval {
		t.Fatalf("interval = %d, want the %d floor", pw.interval, interval)
	}

	write := func(n int64) {
		t.Helper()
		got, err := pw.Write(make([]byte, n))
		if int64(got) != n || err != nil {
			t.Fatalf("Write(%d) = %d, %v; want %d, nil", n, got, err, n)
		}
	}

	write(100)
	if len(reports) != 0 {
		t.Fatalf("reports after 100 bytes = %v, want none before the interval of %d", reports, interval)
	}

	write(interval - 100)
	if len(reports) != 1 || reports[0].done != interval || reports[0].total != total {
		t.Fatalf("reports at exactly the interval = %v, want one {%d %d}", reports, interval, total)
	}

	write(10)
	if len(reports) != 1 {
		t.Fatalf("reports after a further 10 bytes = %v, want still one: the interval runs from the last report", reports)
	}

	t.Run("a failed write reports what reached the destination", func(t *testing.T) {
		failing := NewProgressWriter(context.Background(), &errWriter{err: errors.New("no space left on device")}, total, progress.Tracker{})
		var failures []progressReport
		failing.onProgress = func(written, reportedTotal int64) {
			failures = append(failures, progressReport{done: written, total: reportedTotal})
		}
		if _, err := failing.Write(make([]byte, 10)); err == nil {
			t.Fatal("Write() error = nil, want the destination's failure")
		}
		if len(failures) != 1 {
			t.Errorf("reports on a failed write = %v, want one flush", failures)
		}
	})
}

// progressWaitBound is how long progressProbeMessages gives the whole exchange
// — the tool call and the notifications it produces — before it calls the
// session stalled. It is enormous for an in-memory transport and deliberately
// so: the bound names a hang, it does not measure a speed.
const progressWaitBound = 5 * time.Second

// progressProbeMessages runs fn as the body of a real tool call on an
// in-memory MCP session that carries a progress token, and returns the
// messages the client received, once want of them have arrived.
//
// It exists because the two schedule tests above replace onProgress with a
// sink of their own, which is right for measuring when a report fires and
// leaves the callback the constructor builds — the one that decides what each
// report says — driven by nothing: an inactive tracker returns from its first
// line. Only a live session makes those decisions observable.
func progressProbeMessages(t *testing.T, want int, fn func(ctx context.Context, tracker progress.Tracker)) []string {
	t.Helper()

	var mu sync.Mutex
	var messages []string
	received := make(chan struct{})

	server := mcp.NewServer(&mcp.Implementation{Name: "progress-probe-server", Version: "1.0.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "probe", Description: "copies bytes under a progress tracker"},
		func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			tracker := progress.FromRequest(req)
			if !tracker.IsActive() {
				t.Errorf("tracker inactive inside the tool call: the probe would measure nothing")
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "inactive"}}}, nil, nil
			}
			fn(ctx, tracker)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil, nil
		})

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), serverTransport, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "progress-probe-client", Version: "1.0.0"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			mu.Lock()
			defer mu.Unlock()
			messages = append(messages, req.Params.Message)
			if len(messages) == want {
				close(received)
			}
		},
	})
	session, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	// The call is bounded as well as the wait below, and it has to be: the
	// call completes before the select is even reached, so a stalled tool or a
	// stalled notification would never meet that timeout and would hang the
	// binary until the package deadline instead. One bound serves both, so the
	// two cannot drift apart.
	callCtx, cancelCall := context.WithTimeout(t.Context(), progressWaitBound)
	defer cancelCall()

	if _, callErr := session.CallTool(callCtx, &mcp.CallToolParams{
		Name:      "probe",
		Arguments: map[string]any{},
		Meta:      mcp.Meta{"progressToken": "file-utils-probe"},
	}); callErr != nil {
		t.Fatalf("CallTool: %v", callErr)
	}

	select {
	case <-received:
	case <-time.After(progressWaitBound):
		mu.Lock()
		got := slices.Clone(messages)
		mu.Unlock()
		t.Fatalf("waited for %d progress notifications, got %d: %q", want, len(got), got)
	}

	mu.Lock()
	defer mu.Unlock()
	return slices.Clone(messages)
}

// TestProgressReader_ActiveTracker_ClaimsTheHandoverOnlyOnAKnownTotalReached
// verifies what an upload frame says, which is the half the schedule tests
// cannot see. Two things have to hold and both were stated only by the code
// that does them: the handover line ("uploading to GitLab", the moment after
// which the transfer itself reports nothing) is written when the read has
// reached the total, and it is never written when there is no total to reach,
// because a source of unknown size gives no moment to name.
func TestProgressReader_ActiveTracker_ClaimsTheHandoverOnlyOnAKnownTotalReached(t *testing.T) {
	const size = int64(64 * 1024) // one whole report interval, so a frame fires

	t.Run("the read reaches a known total", func(t *testing.T) {
		messages := progressProbeMessages(t, 1, func(ctx context.Context, tracker progress.Tracker) {
			pr := NewProgressReader(ctx, bytes.NewReader(bytes.Repeat([]byte("x"), int(size))), size, tracker)
			if _, err := io.Copy(io.Discard, pr); err != nil {
				t.Errorf("copy: %v", err)
			}
		})
		want := "Read 65536 bytes, uploading to GitLab"
		if messages[0] != want {
			t.Errorf("frame at the total = %q, want %q", messages[0], want)
		}
	})

	t.Run("the read stops short of a known total", func(t *testing.T) {
		messages := progressProbeMessages(t, 1, func(ctx context.Context, tracker progress.Tracker) {
			pr := NewProgressReader(ctx, bytes.NewReader(bytes.Repeat([]byte("x"), int(size))), size*2, tracker)
			if _, err := io.Copy(io.Discard, pr); err != nil {
				t.Errorf("copy: %v", err)
			}
		})
		want := "Read 65536 / 131072 bytes, preparing the upload"
		if messages[0] != want {
			t.Errorf("frame below the total = %q, want %q", messages[0], want)
		}
	})

	t.Run("the source has no total", func(t *testing.T) {
		messages := progressProbeMessages(t, 1, func(ctx context.Context, tracker progress.Tracker) {
			pr := NewProgressReader(ctx, bytes.NewReader(bytes.Repeat([]byte("x"), int(size))), 0, tracker)
			if _, err := io.Copy(io.Discard, pr); err != nil {
				t.Errorf("copy: %v", err)
			}
		})
		if strings.Contains(messages[0], "uploading to GitLab") {
			t.Errorf("frame with no total = %q, want no claim that the read reached one", messages[0])
		}
		if !strings.Contains(messages[0], "preparing the upload") {
			t.Errorf("frame with no total = %q, want the preparing wording", messages[0])
		}
	})
}

// TestProgressWriter_ActiveTracker_NamesTheTotalOnlyWhenThereIsOne verifies
// the download frame the constructor's callback writes: a known size is shown
// as "N / M bytes", and a stream whose size GitLab did not send is shown as
// "N bytes" alone. The second is the one that matters in practice — a package
// download surfaces no content length, and every frame of one used to read
// "Downloaded 65536 / 0 bytes".
func TestProgressWriter_ActiveTracker_NamesTheTotalOnlyWhenThereIsOne(t *testing.T) {
	const chunk = 64 * 1024 // one whole report interval, so a frame fires

	t.Run("a known total", func(t *testing.T) {
		messages := progressProbeMessages(t, 1, func(ctx context.Context, tracker progress.Tracker) {
			var sink bytes.Buffer
			pw := NewProgressWriter(ctx, &sink, 100000, tracker)
			if _, err := pw.Write(bytes.Repeat([]byte("x"), chunk)); err != nil {
				t.Errorf("write: %v", err)
			}
		})
		want := "Downloaded 65536 / 100000 bytes"
		if messages[0] != want {
			t.Errorf("frame with a total = %q, want %q", messages[0], want)
		}
	})

	t.Run("no total", func(t *testing.T) {
		messages := progressProbeMessages(t, 1, func(ctx context.Context, tracker progress.Tracker) {
			var sink bytes.Buffer
			pw := NewProgressWriter(ctx, &sink, 0, tracker)
			if _, err := pw.Write(bytes.Repeat([]byte("x"), chunk)); err != nil {
				t.Errorf("write: %v", err)
			}
		})
		want := "Downloaded 65536 bytes"
		if messages[0] != want {
			t.Errorf("frame with no total = %q, want %q", messages[0], want)
		}
	})
}

// errWriter fails every write, standing in for a destination that runs out of
// space part-way through a download.
type errWriter struct{ err error }

// Write reports errWriter's configured failure without consuming p.
func (w *errWriter) Write([]byte) (int, error) { return 0, w.err }

// TestProgressReportInterval verifies the interval calculation logic.
func TestProgressReportInterval(t *testing.T) {
	tests := []struct {
		name    string
		total   int64
		wantMin int64
		wantMax int64
	}{
		{"small file (100KB)", 100 * 1024, 64 * 1024, 64 * 1024},
		{"medium file (10MB)", 10 * 1024 * 1024, 64 * 1024, 1024 * 1024},
		{"large file (100MB)", 100 * 1024 * 1024, 1024 * 1024, 1024 * 1024},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ProgressReportInterval(tt.total)
			if got < tt.wantMin || got > tt.wantMax {
				t.Errorf("ProgressReportInterval(%d) = %d, want between %d and %d",
					tt.total, got, tt.wantMin, tt.wantMax)
			}
		})
	}
}

// TestValidatePackageName contains table-driven tests for package name validation.
func TestValidatePackageName(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"valid simple", "my-package", false},
		{"valid with version path", "my-org/my-package", false},
		{"valid alphanumeric", "pkg123", false},
		{"valid with dots", "com.example.pkg", false},
		{"valid with plus", "my+package", false},
		{"valid with tilde", "my~package", false},
		{"valid with at", "my@package", false},
		{"empty", "", true},
		{"starts with dot", ".hidden", true},
		{"starts with dash", "-invalid", true},
		{"contains space", "my package", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePackageName(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidatePackageName(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
		})
	}
}

// TestValidatePackageFileName contains table-driven tests for filename validation.
func TestValidatePackageFileName(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"valid simple", "file.txt", false},
		{"valid complex", "my-pkg_v1.0+build.tar.gz", false},
		{"valid with dots", "archive.tar.gz", false},
		{"empty", "", true},
		{"contains space", "my file.txt", true},
		{"starts with tilde", "~tempfile", true},
		{"starts with at", "@scope", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePackageFileName(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidatePackageFileName(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
		})
	}
}

// TestSetGet_UploadConfig verifies that SetUploadConfig stores custom values
// and GetUploadConfig retrieves them. Restores defaults after the test.
func TestSetGet_UploadConfig(t *testing.T) {
	orig := GetUploadConfig()
	t.Cleanup(func() {
		SetUploadConfig(orig.MaxFileSize)
	})

	SetUploadConfig(4096)
	got := GetUploadConfig()

	if got.MaxFileSize != 4096 {
		t.Errorf("MaxFileSize = %d, want 4096", got.MaxFileSize)
	}
}

// TestComputeSHA256_NonexistentFile verifies that ComputeSHA256 returns an
// error when the file does not exist (covers the os.Open error branch).
func TestComputeSHA256_NonexistentFile(t *testing.T) {
	_, err := ComputeSHA256(filepath.Join(t.TempDir(), "does-not-exist.bin"))
	if err == nil {
		t.Fatal("expected error for nonexistent file, got nil")
	}
}

// TestComputeSHA256Reader_ErrorReader verifies that ComputeSHA256Reader
// propagates errors from a failing io.Reader (covers the io.Copy error branch).
func TestComputeSHA256Reader_ErrorReader(t *testing.T) {
	failReader := &errReader{err: io.ErrUnexpectedEOF}
	_, err := ComputeSHA256Reader(failReader)
	if err == nil {
		t.Fatal("expected error from failing reader, got nil")
	}
}

// errReader is a test helper that always returns the configured error.
type errReader struct{ err error }

// Read streams data from errReader into p.
func (r *errReader) Read([]byte) (int, error) { return 0, r.err }

// TestProgressWriter_ReportsAtInterval verifies that the progress report
// branch triggers when written bytes exceed the report interval threshold.
func TestProgressWriter_ReportsAtInterval(t *testing.T) {
	var buf bytes.Buffer
	total := int64(100)

	tracker := progress.Tracker{}
	pw := NewProgressWriter(context.Background(), &buf, total, tracker)

	// Force a very small interval so the write triggers the report branch.
	pw.interval = 1

	data := []byte("hello world")
	n, err := pw.Write(data)
	if err != nil {
		t.Fatalf("unexpected write error: %v", err)
	}
	if n != len(data) {
		t.Errorf("wrote %d bytes, want %d", n, len(data))
	}
	if pw.lastReport != int64(len(data)) {
		t.Errorf("lastReport = %d, want %d (should update after interval)", pw.lastReport, len(data))
	}
}

// TestOpenAndValidateFile_UnreadableFile_ReturnsOpenError verifies that
// [OpenAndValidateFile] surfaces the os.Open error when the file exists and
// passes the stat/regular/size checks but cannot be opened for reading
// (mode 0o000). This exercises the open-failure branch that runs after all
// validations succeed.
func TestOpenAndValidateFile_UnreadableFile_ReturnsOpenError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file permission bits are not enforced the same way on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission bits are not enforced")
	}

	path := filepath.Join(t.TempDir(), "secret.bin")
	if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	f, info, err := OpenAndValidateFile(path, 0)
	if f != nil {
		f.Close()
	}
	if err == nil {
		t.Fatal("OpenAndValidateFile(unreadable) error = nil, want open error")
	}
	if info != nil {
		t.Errorf("OpenAndValidateFile(unreadable) info = %v, want nil", info)
	}
	if !strings.Contains(err.Error(), "open ") {
		t.Errorf("OpenAndValidateFile(unreadable) error = %q, want it to mention open", err)
	}
}

// TestCanonicalImportArchivePath_DeletedCwd_ReturnsResolveError verifies that
// [CanonicalImportArchivePath] fails cleanly for a relative archive path when
// the current working directory has been removed. On Linux os.Getwd fails and
// the filepath.Abs error branch ("resolve archive path") is exercised; on
// macOS getcwd still succeeds for a deleted cwd (vnode name cache), so the
// failure surfaces at symlink resolution instead — both are resolve errors.
// The same deleted-cwd state verifies that canonicalDirPath also fails for a
// relative allowlist directory.
func TestCanonicalImportArchivePath_DeletedCwd_ReturnsResolveError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("removing the current working directory is not supported on Windows")
	}

	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Remove(dir); err != nil {
		t.Skipf("cannot remove current working directory: %v", err)
	}

	_, err := CanonicalImportArchivePath("export.tar.gz")
	if err == nil {
		t.Fatal("CanonicalImportArchivePath(relative, deleted cwd) error = nil, want error")
	}
	if !strings.Contains(err.Error(), "resolve archive") {
		t.Errorf("CanonicalImportArchivePath() error = %q, want a 'resolve archive' error", err)
	}

	if _, dirErr := canonicalDirPath("relative-allowlist-dir"); dirErr == nil {
		t.Error("canonicalDirPath(relative, deleted cwd) error = nil, want error")
	}
}

// TestAllowedLocalDirs_ImplicitRootsThatCannotBeResolved_AreSkipped verifies
// the two implicit roots drop out of the allow-list when they cannot be
// resolved, and silently, since the operator never named them: a working
// directory that no longer exists, and a temp directory that does not.
func TestAllowedLocalDirs_ImplicitRootsThatCannotBeResolved_AreSkipped(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux fails os.Getwd for a removed working directory, and reads TMPDIR for os.TempDir")
	}
	t.Setenv(UploadDirAllowlistEnv, "")
	missingTemp := filepath.Join(t.TempDir(), "no-such-temp")
	t.Setenv("TMPDIR", missingTemp)

	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Remove(dir); err != nil {
		t.Skipf("cannot remove current working directory: %v", err)
	}

	if got := allowedLocalDirs(uploadDirAllowlistSetting); len(got) != 0 {
		t.Errorf("allowedLocalDirs() = %v, want no directory once both implicit roots are unresolvable", got)
	}
}

// TestAllowedLocalDirs_ATempDirThatDoesNotExist_IsSkippedSilently covers the
// temporary directory dropping out of the allow-list, on every platform
// (issue 1212): the test above needs a working directory Linux alone lets it
// remove, so on Windows and macOS an implicit root that cannot be resolved was
// never reached. The variable os.TempDir reads is TMPDIR on Unix and TMP, then
// TEMP, on Windows, so all three name a directory that is not there. An
// implicit root the operator never named is dropped without a warning; only a
// configured one is warned about.
func TestAllowedLocalDirs_ATempDirThatDoesNotExist_IsSkippedSilently(t *testing.T) {
	missingTemp := filepath.Join(t.TempDir(), "no-such-temp")
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, missingTemp)
	}
	t.Setenv(UploadDirAllowlistEnv, "")
	if got := os.TempDir(); got != missingTemp { //nolint:usetesting // What os.TempDir reads is the premise under test, not a directory to write into.
		t.Fatalf("os.TempDir() = %q, want %q from the variables this test set", got, missingTemp)
	}
	var logged bytes.Buffer
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))

	for _, dir := range allowedLocalDirs(uploadDirAllowlistSetting) {
		if strings.Contains(dir, "no-such-temp") {
			t.Errorf("allowedLocalDirs() kept %q, a temporary directory that does not exist", dir)
		}
	}
	if strings.Contains(logged.String(), "skipping invalid allowlist directory") {
		t.Errorf("an implicit root the operator never named was warned about:\n%s", logged.String())
	}
}

// TestCanonicalLocalPaths_DeletedCwd_ReturnsResolveError is the same deleted
// working directory put to the upload and download resolvers, which make a
// relative path absolute the same way and must refuse the same way rather
// than resolve it against a directory that is gone.
func TestCanonicalLocalPaths_DeletedCwd_ReturnsResolveError(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux fails os.Getwd for a removed working directory")
	}

	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Remove(dir); err != nil {
		t.Skipf("cannot remove current working directory: %v", err)
	}

	if _, err := CanonicalLocalFilePath("upload.txt"); err == nil || !strings.HasPrefix(err.Error(), "resolve file path: ") {
		t.Errorf("CanonicalLocalFilePath(relative, deleted cwd) error = %v, want the 'resolve file path' refusal", err)
	}
	if _, err := canonicalDownloadOutputPath("artifact.bin"); err == nil || !strings.HasPrefix(err.Error(), "resolve output path: ") {
		t.Errorf("canonicalDownloadOutputPath(relative, deleted cwd) error = %v, want the 'resolve output path' refusal", err)
	}
}

// errNoWorkingDir stands in for the answer os.Getwd gives, and filepath.Abs
// with it, once the working directory has been removed under the process.
var errNoWorkingDir = errors.New("getwd: no such file or directory")

// TestLocalPaths_AWorkingDirectoryThatCannotBeRead_AreRefused verifies each
// resolver refuses a relative path, under its own prefix, when it cannot be
// made absolute, on every platform (issue 1212). The two deleted-cwd tests
// above remove the working directory, which only Linux turns into an error,
// so on Windows and macOS these branches were never taken. Here filepath.Abs
// answers through its seam with the error Linux gives.
func TestLocalPaths_AWorkingDirectoryThatCannotBeRead_AreRefused(t *testing.T) {
	replaceForTest(t, &absPath, func(string) (string, error) { return "", errNoWorkingDir })
	for _, tt := range []struct {
		name    string
		resolve func() error
		prefix  string
	}{
		{name: "a file to upload", resolve: func() error { _, err := CanonicalLocalFilePath("upload.txt"); return err }, prefix: "resolve file path: "},
		{name: "a download destination", resolve: func() error { _, err := canonicalDownloadOutputPath("artifact.bin"); return err }, prefix: "resolve output path: "},
		{name: "an import archive", resolve: func() error { _, err := CanonicalImportArchivePath("export.tar.gz"); return err }, prefix: "resolve archive path: "},
		{name: "an allow-list directory", resolve: func() error { _, err := canonicalDirPath("relative-allowlist-dir"); return err }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.resolve(); !errors.Is(err, errNoWorkingDir) || !strings.HasPrefix(err.Error(), tt.prefix) {
				t.Errorf("error = %v, want the working directory's failure under %q", err, tt.prefix)
			}
		})
	}
}

// TestAllowedLocalDirs_AWorkingDirectoryThatCannotBeRead_IsLeftOut verifies
// the working directory drops out of the allow-list when it cannot be read,
// leaving the temporary directory, on every platform (issue 1212): only Linux
// fails os.Getwd for a removed working directory, so elsewhere the working
// directory was always read. os.Getwd answers through its seam here.
func TestAllowedLocalDirs_AWorkingDirectoryThatCannotBeRead_IsLeftOut(t *testing.T) {
	t.Setenv(UploadDirAllowlistEnv, "")
	temp, err := canonicalDirPath(os.TempDir()) //nolint:usetesting // The implicit root itself is what the allow-list is compared with.
	if err != nil {
		t.Fatalf("canonicalDirPath(os.TempDir()) error = %v", err)
	}
	replaceForTest(t, &workingDir, func() (string, error) { return "", errNoWorkingDir })

	if got := allowedLocalDirs(uploadDirAllowlistSetting); len(got) != 1 || got[0] != temp {
		t.Errorf("allowedLocalDirs() = %v, want only the temporary directory %q", got, temp)
	}
}

// TestPathWithinBase_RelError_ReturnsFalse verifies that pathWithinBase
// returns false when filepath.Rel cannot relate the two paths (an absolute
// target against a relative base), instead of panicking or misclassifying.
func TestPathWithinBase_RelError_ReturnsFalse(t *testing.T) {
	if pathWithinBase("/absolute/target", "relative-base") {
		t.Error(`pathWithinBase("/absolute/target", "relative-base") = true, want false`)
	}
}

// makeDirs creates each directory or fails the test, so a containment fixture
// reads as one line instead of a loop that asserts.
func makeDirs(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if err := os.Mkdir(dir, 0o750); err != nil {
			t.Fatalf("Mkdir(%q) error = %v", dir, err)
		}
	}
}

// confineLocalPathRoots points the default local-path allow-list roots (the
// working directory and the OS temp directory) at dir, so that a sibling of
// dir is genuinely outside every allowed root without the test needing a
// writable location outside the sandbox.
func confineLocalPathRoots(t *testing.T, dir string) {
	t.Helper()
	testutil.IsolateTempDir(t, dir)
	t.Chdir(dir)
}

// TestOpenAndValidateFile_OutsideAllowedDirs_Rejected verifies that a
// caller-supplied file_path is confined to the allow-listed roots: a file
// inside the workspace is opened, while an absolute path outside it, a
// parent-traversal escape and a symlink inside the workspace whose target
// lives outside are all refused before any byte is read.
func TestOpenAndValidateFile_OutsideAllowedDirs_Rejected(t *testing.T) {
	root := t.TempDir()
	allowed := filepath.Join(root, "workspace")
	outside := filepath.Join(root, "secrets")
	makeDirs(t, allowed, outside)
	secret := filepath.Join(outside, "id_rsa")
	if err := os.WriteFile(secret, []byte("PRIVATE KEY"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	inside := filepath.Join(allowed, "upload.txt")
	if err := os.WriteFile(inside, []byte("payload"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	link := filepath.Join(allowed, "innocent.txt")
	symlinked := os.Symlink(secret, link) == nil

	confineLocalPathRoots(t, allowed)

	tests := []struct {
		name    string
		path    string
		wantErr bool
		skip    bool
	}{
		{name: "file inside the allowed root is opened", path: inside},
		{name: "absolute path outside every allowed root is refused", path: secret, wantErr: true},
		{name: "parent traversal out of the allowed root is refused", path: filepath.Join(allowed, "..", "secrets", "id_rsa"), wantErr: true},
		{name: "symlink inside the root pointing outside is refused", path: link, wantErr: true, skip: !symlinked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.skip {
				t.Skip("symlinks unsupported on this platform")
			}
			f, _, err := OpenAndValidateFile(tt.path, 0)
			if f != nil {
				f.Close()
			}
			if tt.wantErr {
				if err == nil {
					t.Fatalf("OpenAndValidateFile(%q) error = nil, want refusal", tt.path)
				}
				if !strings.Contains(err.Error(), "outside allowed") {
					t.Errorf("OpenAndValidateFile(%q) error = %q, want it to name the allow-list", tt.path, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("OpenAndValidateFile(%q) error = %v, want success", tt.path, err)
			}
		})
	}
}

// TestOpenAndValidateFile_ConfiguredUploadDir_Accepted verifies that an
// operator can extend the read allow-list with GITLAB_MCP_ALLOWED_UPLOAD_DIRS
// so a file outside the workspace remains uploadable when they say so.
func TestOpenAndValidateFile_ConfiguredUploadDir_Accepted(t *testing.T) {
	root := t.TempDir()
	allowed := filepath.Join(root, "workspace")
	configured := filepath.Join(root, "assets")
	makeDirs(t, allowed, configured)
	path := filepath.Join(configured, "logo.png")
	if err := os.WriteFile(path, []byte("png"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	confineLocalPathRoots(t, allowed)

	if f, _, err := OpenAndValidateFile(path, 0); err == nil {
		f.Close()
		t.Fatal("OpenAndValidateFile() error = nil before the directory is allow-listed, want refusal")
	}

	t.Setenv(UploadDirAllowlistEnv, configured)
	f, _, err := OpenAndValidateFile(path, 0)
	if err != nil {
		t.Fatalf("OpenAndValidateFile() error = %v, want success once %s names the directory", err, UploadDirAllowlistEnv)
	}
	f.Close()
}

// TestOpenAndValidateFile_HTTPTransport_Refused verifies that a server reached
// over HTTP refuses local file reads outright: the caller is remote and has no
// files on this machine, so file_path can only ever name someone else's.
func TestOpenAndValidateFile_HTTPTransport_Refused(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "upload.txt")
	if err := os.WriteFile(path, []byte("payload"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	SetLocalFilesystemAccess(false)
	t.Cleanup(func() { SetLocalFilesystemAccess(true) })

	f, _, err := OpenAndValidateFile(path, 0)
	if f != nil {
		f.Close()
	}
	if err == nil {
		t.Fatal("OpenAndValidateFile() error = nil in HTTP mode, want refusal")
	}
	if !strings.Contains(err.Error(), "content_base64") {
		t.Errorf("OpenAndValidateFile() error = %q, want it to point at content_base64", err)
	}
}

// TestCanonicalDownloadOutputPath_Containment verifies that a download
// destination is confined to the allow-listed roots, that a symlink anywhere
// on the path cannot redirect the write, and that a rejected destination
// leaves nothing behind on disk.
func TestCanonicalDownloadOutputPath_Containment(t *testing.T) {
	root := t.TempDir()
	allowed := filepath.Join(root, "workspace")
	outside := filepath.Join(root, "home")
	makeDirs(t, allowed, outside)
	existing := filepath.Join(outside, ".gitlab-mcp-server.env")
	if err := os.WriteFile(existing, []byte("GITLAB_URL=https://gitlab.example\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	linkDir := filepath.Join(allowed, "escape")
	symlinked := os.Symlink(outside, linkDir) == nil

	confineLocalPathRoots(t, allowed)

	tests := []struct {
		name    string
		path    string
		wantErr bool
		skip    bool
	}{
		{name: "nested destination inside the allowed root is accepted", path: filepath.Join(allowed, "build", "artifact.bin")},
		{name: "absolute destination outside every allowed root is refused", path: existing, wantErr: true},
		{name: "parent traversal out of the allowed root is refused", path: filepath.Join(allowed, "..", "home", "stolen.bin"), wantErr: true},
		{name: "symlinked parent directory pointing outside is refused", path: filepath.Join(linkDir, "planted.env"), wantErr: true, skip: !symlinked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.skip {
				t.Skip("symlinks unsupported on this platform")
			}
			_, beforeErr := os.Lstat(tt.path)
			got, err := canonicalDownloadOutputPath(tt.path)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("canonicalDownloadOutputPath(%q) = %q, want refusal", tt.path, got)
				}
				_, afterErr := os.Lstat(tt.path)
				if errors.Is(beforeErr, os.ErrNotExist) && !errors.Is(afterErr, os.ErrNotExist) {
					t.Errorf("os.Lstat(%q) error = %v after refusal, want nothing created", tt.path, afterErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("canonicalDownloadOutputPath(%q) error = %v, want success", tt.path, err)
			}
			if _, statErr := os.Lstat(filepath.Dir(got)); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("os.Lstat(parent of %q) error = %v, want the parent still uncreated", got, statErr)
			}
		})
	}
}

// TestCanonicalDownloadOutputPath_SymlinkDestination_ResolvedOrRefused
// verifies what the documentation says of a destination that is already a
// symlink: one naming a regular file inside the roots is resolved to that
// file, and one that dangles, names a directory, or leads outside the roots
// is refused.
//
// The dangling link and the link to a directory are the two cases the leaf
// check refuses. The link leading outside is refused by the containment
// check instead, since resolution replaces it with its target before the
// leaf is looked at; asserting the message is what tells the two apart.
func TestCanonicalDownloadOutputPath_SymlinkDestination_ResolvedOrRefused(t *testing.T) {
	root := t.TempDir()
	allowed := filepath.Join(root, "workspace")
	outside := filepath.Join(root, "home")
	makeDirs(t, allowed, outside)
	confineLocalPathRoots(t, allowed)
	outsideTarget := filepath.Join(outside, "authorized_keys")
	insideTarget := filepath.Join(allowed, "real.bin")
	if err := errors.Join(
		os.WriteFile(outsideTarget, []byte("content\n"), 0o600),
		os.WriteFile(insideTarget, []byte("content\n"), 0o600),
	); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	canonicalInsideTarget, evalErr := filepath.EvalSymlinks(insideTarget)
	if evalErr != nil {
		t.Fatalf("EvalSymlinks(%q) error = %v", insideTarget, evalErr)
	}

	tests := []struct {
		name    string
		link    string
		target  string
		want    string
		wantMsg string
	}{
		{name: "a link to a regular file inside the roots is resolved to that file", link: "to-real.bin", target: insideTarget, want: canonicalInsideTarget},
		{name: "a dangling link inside the roots is refused", link: "dangling.bin", target: filepath.Join(allowed, "missing.bin"), wantMsg: "already exists and is not a regular file"},
		{name: "a link to a directory inside the roots is refused", link: "to-directory.bin", target: allowed, wantMsg: "already exists and is not a regular file"},
		{name: "a link to a file outside the roots is refused", link: "to-outside.bin", target: outsideTarget, wantMsg: "outside allowed directories"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			link := filepath.Join(allowed, tt.link)
			if symlinkErr := os.Symlink(tt.target, link); symlinkErr != nil {
				t.Skipf("symlink unsupported: %v", symlinkErr)
			}
			got, err := canonicalDownloadOutputPath(link)
			if tt.wantMsg != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantMsg) {
					t.Errorf("canonicalDownloadOutputPath(%q) = %q, %v, want a refusal naming %q", link, got, err, tt.wantMsg)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("canonicalDownloadOutputPath(%q) = %q, %v, want %q", link, got, err, tt.want)
			}
		})
	}
}

// TestCanonicalDownloadOutputPath_UnusablePath_RefusedBeforeContainment verifies the three
// refusals a download destination meets before the allow-list is consulted: an
// empty path, a path running through a regular file as though it were a
// directory, which the ancestor walk cannot resolve and must not take for a
// path that merely does not exist yet, and an existing directory, which a
// download would have to replace to write.
func TestCanonicalDownloadOutputPath_UnusablePath_RefusedBeforeContainment(t *testing.T) {
	root := t.TempDir()
	confineLocalPathRoots(t, root)
	file := filepath.Join(root, "notes.txt")
	if err := os.WriteFile(file, []byte("notes"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	existingDir := filepath.Join(root, "downloads")
	makeDirs(t, existingDir)
	canonicalExistingDir, evalErr := filepath.EvalSymlinks(existingDir)
	if evalErr != nil {
		t.Fatalf("EvalSymlinks(%q) error = %v", existingDir, evalErr)
	}

	tests := []struct {
		name       string
		path       string
		wantPrefix string
	}{
		{name: "an empty path", path: "", wantPrefix: "output path is required"},
		{name: "a path through a regular file", path: filepath.Join(file, "sub", "artifact.bin"), wantPrefix: "resolve output path " + filepath.Join(file, "sub", "artifact.bin") + ": "},
		{name: "an existing directory", path: existingDir, wantPrefix: "output path " + canonicalExistingDir + " already exists and is not a regular file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := canonicalDownloadOutputPath(tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.wantPrefix) {
				t.Fatalf("canonicalDownloadOutputPath(%q) = (%q, %v), want an error starting %q", tt.path, got, err, tt.wantPrefix)
			}
			if got != "" {
				t.Errorf("canonicalDownloadOutputPath(%q) = %q beside the error, want the empty string", tt.path, got)
			}
		})
	}
}

// TestJoinBelowDirectory_RefusesAnAncestorThatIsNotADirectory verifies the
// check the ancestor walk ends in: a tail is rejoined only below a directory,
// and a regular file or a vanished ancestor is refused. On Linux the walk
// never reaches a regular file, since a path through one fails with ENOTDIR
// first, so the check is driven directly here; on Windows it is what makes a
// path through a regular file fail at all, which the download refusal test
// above asserts end to end.
func TestJoinBelowDirectory_RefusesAnAncestorThatIsNotADirectory(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "notes.txt")
	if err := os.WriteFile(file, []byte("notes"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	tail := filepath.Join("sub", "artifact.bin")

	tests := []struct {
		name       string
		dir        string
		want       string
		wantErr    string
		wantNotExt bool
	}{
		{name: "a directory", dir: root, want: filepath.Join(root, tail)},
		{name: "a regular file", dir: file, wantErr: file + " is not a directory"},
		{name: "an ancestor that vanished", dir: filepath.Join(root, "gone"), wantNotExt: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := joinBelowDirectory(tt.dir, tail)
			switch {
			case tt.wantErr != "":
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("joinBelowDirectory(%q) = (%q, %v), want the error %q", tt.dir, got, err, tt.wantErr)
				}
			case tt.wantNotExt:
				if !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("joinBelowDirectory(%q) = (%q, %v), want an error wrapping fs.ErrNotExist", tt.dir, got, err)
				}
			default:
				if err != nil || got != tt.want {
					t.Fatalf("joinBelowDirectory(%q) = (%q, %v), want (%q, nil)", tt.dir, got, err, tt.want)
				}
				return
			}
			if got != "" {
				t.Errorf("joinBelowDirectory(%q) = %q beside the error, want the empty string", tt.dir, got)
			}
		})
	}
}

// TestCanonicalLocalDirPath_EmptyOrOverHTTP_RefusedBeforeResolution verifies the two
// refusals a directory path meets before anything on disk is looked at: an
// empty path, and any path at all when the server is reached over HTTP, where
// it would name a directory on the server rather than the caller's.
func TestCanonicalLocalDirPath_EmptyOrOverHTTP_RefusedBeforeResolution(t *testing.T) {
	if _, err := CanonicalLocalDirPath(""); err == nil || err.Error() != "directory path is required" {
		t.Errorf("CanonicalLocalDirPath(\"\") error = %v, want the required-path refusal", err)
	}

	SetLocalFilesystemAccess(false)
	t.Cleanup(func() { SetLocalFilesystemAccess(true) })
	got, err := CanonicalLocalDirPath(t.TempDir())
	if err == nil || !strings.HasPrefix(err.Error(), "directory_path is disabled when the server is reached over HTTP") {
		t.Errorf("CanonicalLocalDirPath() in HTTP mode = (%q, %v), want the HTTP refusal", got, err)
	}
}

// TestLocalFilesystemAccessAllowed_EachSetting_ReportsWhatWasSet verifies that the policy
// query answers with what [SetLocalFilesystemAccess] last stored, both ways,
// since every caller-supplied path is gated on it.
func TestLocalFilesystemAccessAllowed_EachSetting_ReportsWhatWasSet(t *testing.T) {
	original := LocalFilesystemAccessAllowed()
	t.Cleanup(func() { SetLocalFilesystemAccess(original) })

	SetLocalFilesystemAccess(false)
	if LocalFilesystemAccessAllowed() {
		t.Error("LocalFilesystemAccessAllowed() = true after SetLocalFilesystemAccess(false)")
	}
	SetLocalFilesystemAccess(true)
	if !LocalFilesystemAccessAllowed() {
		t.Error("LocalFilesystemAccessAllowed() = false after SetLocalFilesystemAccess(true)")
	}
}

// TestCanonicalImportArchivePath_HTTPTransport_Refused verifies that an import
// archive path answers to the same transport rule as file_path: a remote
// caller never placed an archive on this machine.
func TestCanonicalImportArchivePath_HTTPTransport_Refused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project-export.tar.gz")
	if err := os.WriteFile(path, []byte("archive"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	SetLocalFilesystemAccess(false)
	t.Cleanup(func() { SetLocalFilesystemAccess(true) })

	if got, err := CanonicalImportArchivePath(path); err == nil {
		t.Fatalf("CanonicalImportArchivePath() = %q in HTTP mode, want refusal", got)
	}
}

// TestCanonicalDownloadOutputPath_HTTPTransport_Refused verifies that a server
// reached over HTTP writes nothing to its own disk on a remote caller's word.
func TestCanonicalDownloadOutputPath_HTTPTransport_Refused(t *testing.T) {
	dir := t.TempDir()
	SetLocalFilesystemAccess(false)
	t.Cleanup(func() { SetLocalFilesystemAccess(true) })

	if got, err := canonicalDownloadOutputPath(filepath.Join(dir, "artifact.bin")); err == nil {
		t.Fatalf("canonicalDownloadOutputPath() = %q in HTTP mode, want refusal", got)
	}
}

// TestCanonicalLocalDirPath_Containment verifies that a caller-supplied
// directory (package.publish_directory) is confined the same way a single
// file path is, and that a symlinked directory cannot escape the allow-list.
func TestCanonicalLocalDirPath_Containment(t *testing.T) {
	root := t.TempDir()
	allowed := filepath.Join(root, "workspace")
	outside := filepath.Join(root, "secrets")
	makeDirs(t, allowed, outside)
	link := filepath.Join(allowed, "linked")
	symlinked := os.Symlink(outside, link) == nil
	confineLocalPathRoots(t, allowed)

	tests := []struct {
		name    string
		path    string
		wantErr bool
		skip    bool
	}{
		{name: "directory inside the allowed root is accepted", path: allowed},
		{name: "directory outside every allowed root is refused", path: outside, wantErr: true},
		{name: "symlinked directory pointing outside is refused", path: link, wantErr: true, skip: !symlinked},
		{name: "missing directory is refused", path: filepath.Join(allowed, "absent"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.skip {
				t.Skip("symlinks unsupported on this platform")
			}
			got, err := CanonicalLocalDirPath(tt.path)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("CanonicalLocalDirPath(%q) = %q, want refusal", tt.path, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("CanonicalLocalDirPath(%q) error = %v, want success", tt.path, err)
			}
		})
	}
}

// TestAllowedLocalDirs_SkipsFilesystemRootWorkingDirectory verifies that a
// server started with the filesystem root as its working directory — which is
// what Claude Desktop does — does not thereby allow-list the whole disk.
//
// The root is the one of the volume the test runs on, "/" on Unix and the
// drive's root on Windows, where the root is spelled per volume; it used to
// skip there, so the root was never a working directory a Windows test had
// (issue 1212).
func TestAllowedLocalDirs_SkipsFilesystemRootWorkingDirectory(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd() error = %v", err)
	}
	root := filepath.VolumeName(wd) + string(filepath.Separator)
	testutil.IsolateTempDir(t, t.TempDir())
	t.Chdir(root)

	for _, dir := range allowedLocalDirs(uploadDirAllowlistSetting) {
		if dir == root {
			t.Fatalf("allowedLocalDirs() included %q, want the filesystem root skipped", root)
		}
	}
}

// useHomeDir points userHomeDir at dir for the duration of the test.
//
// The function is replaced rather than $HOME set, because os.UserHomeDir reads
// a different variable per platform and this test is about the policy, not
// about which variable a platform consults.
func useHomeDir(t *testing.T, dir string) {
	t.Helper()
	original := userHomeDir
	userHomeDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { userHomeDir = original })
}

// TestAllowedLocalDirs_SkipsHomeWorkingDirectory verifies that a server whose
// working directory is the user's home directory does not thereby allow-list
// the whole home directory.
//
// It is the same argument as the filesystem-root case one level down, and it is
// not hypothetical: the home directory holds ~/.ssh, ~/.aws, the browser
// profiles, and this server's own ~/.gitlab-mcp-server.env. Implicitly
// allow-listing it would mean a file_path naming that last file uploads the
// GITLAB_TOKEN the containment exists to protect.
func TestAllowedLocalDirs_SkipsHomeWorkingDirectory(t *testing.T) {
	home := t.TempDir()
	testutil.IsolateTempDir(t, t.TempDir())
	useHomeDir(t, home)
	t.Chdir(home)

	canonicalHome, err := canonicalDirPath(home)
	if err != nil {
		t.Fatalf("canonicalDirPath(%q) error = %v", home, err)
	}
	for _, dir := range allowedLocalDirs(uploadDirAllowlistSetting) {
		if dir == canonicalHome {
			t.Fatalf("allowedLocalDirs() included the home directory %q, want it skipped", canonicalHome)
		}
	}
}

// TestAllowedLocalDirs_SaysWhyTheHomeRootWasDropped verifies the operator is
// told, and told what to do about it.
//
// The warning is the half that makes the safe default acceptable. Without it a
// user whose workspace is their home directory sees a working setup start
// failing with "outside the allowed directories" and has nothing pointing at
// the cause or the one-variable remedy.
func TestAllowedLocalDirs_SaysWhyTheHomeRootWasDropped(t *testing.T) {
	home := t.TempDir()
	testutil.IsolateTempDir(t, t.TempDir())
	useHomeDir(t, home)
	t.Chdir(home)

	var buf bytes.Buffer
	originalLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	warnedBefore := homeDirWarned.Swap(false)
	t.Cleanup(func() {
		slog.SetDefault(originalLogger)
		homeDirWarned.Store(warnedBefore)
	})

	allowedLocalDirs(uploadDirAllowlistSetting)
	allowedLocalDirs(downloadDirAllowlistSetting)

	logged := buf.String()
	for _, want := range []string{
		"working directory is the home directory",
		UploadDirAllowlistEnv,
		DownloadDirAllowlistEnv,
		ImportArchiveAllowlistEnv,
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(logged, want) {
				t.Errorf("warning = %q, want it to mention %q", logged, want)
			}
		})
	}
	if lines := strings.Count(strings.TrimSpace(logged), "\n") + 1; lines != 1 {
		t.Errorf("warning lines = %d, want exactly 1 for two allowlist lookups: %s", lines, logged)
	}
}

// TestAllowedLocalDirs_HomeIsReachableWhenTheOperatorNamesIt verifies the home
// directory is skipped as an *implicit* root and not forbidden.
//
// An operator whose workspace really is their home directory has a one-variable
// remedy, which is what makes the safe default acceptable: without this, the
// change would be a policy decision taken on their behalf rather than a default
// they can override.
func TestAllowedLocalDirs_HomeIsReachableWhenTheOperatorNamesIt(t *testing.T) {
	home := t.TempDir()
	testutil.IsolateTempDir(t, t.TempDir())
	useHomeDir(t, home)
	t.Chdir(home)
	t.Setenv(UploadDirAllowlistEnv, home)

	canonicalHome, err := canonicalDirPath(home)
	if err != nil {
		t.Fatalf("canonicalDirPath(%q) error = %v", home, err)
	}
	if !slices.Contains(allowedLocalDirs(uploadDirAllowlistSetting), canonicalHome) {
		t.Errorf("allowedLocalDirs() = %v, want it to contain the explicitly allowed home %q",
			allowedLocalDirs(uploadDirAllowlistSetting), canonicalHome)
	}
}

// TestAllowedLocalDirs_KeepsAnOrdinaryWorkingDirectory verifies the ordinary
// case is untouched: a workspace that is neither the filesystem root nor the
// home directory stays an implicit root.
//
// It is the guard against passing the two tests above by dropping the working
// directory altogether, which would silently break every stdio deployment.
func TestAllowedLocalDirs_KeepsAnOrdinaryWorkingDirectory(t *testing.T) {
	home := t.TempDir()
	workspace := filepath.Join(home, "workspace")
	if err := os.Mkdir(workspace, 0o750); err != nil {
		t.Fatalf("creating the workspace: %v", err)
	}
	testutil.IsolateTempDir(t, t.TempDir())
	useHomeDir(t, home)
	t.Chdir(workspace)

	canonicalWorkspace, err := canonicalDirPath(workspace)
	if err != nil {
		t.Fatalf("canonicalDirPath(%q) error = %v", workspace, err)
	}
	if !slices.Contains(allowedLocalDirs(uploadDirAllowlistSetting), canonicalWorkspace) {
		t.Errorf("allowedLocalDirs() = %v, want it to contain the working directory %q",
			allowedLocalDirs(uploadDirAllowlistSetting), canonicalWorkspace)
	}
}

// TestSkipHomeAsImplicitRoot_KeepsTheWorkingDirectoryWhenHomeIsUnknown verifies
// the failure direction.
//
// A platform where the home directory cannot be resolved must keep the working
// directory as a root: that is the behavior every deployment already has, and
// narrowing the allow-list on a lookup failure would break file_path for
// reasons no operator could see.
func TestSkipHomeAsImplicitRoot_KeepsTheWorkingDirectoryWhenHomeIsUnknown(t *testing.T) {
	tests := []struct {
		name string
		home func() (string, error)
	}{
		{name: "lookup fails", home: func() (string, error) { return "", errors.New("no home directory") }},
		{name: "lookup returns nothing", home: func() (string, error) { return "", nil }},
		{name: "home does not exist", home: func() (string, error) { return filepath.Join(t.TempDir(), "absent"), nil }},
	}
	t.Run("the working directory does not resolve", func(t *testing.T) {
		home := t.TempDir()
		original := userHomeDir
		userHomeDir = func() (string, error) { return home, nil }
		t.Cleanup(func() { userHomeDir = original })

		// Compared as written, a working directory that is gone cannot be the
		// home directory, so the answer stays the one every deployment had.
		if skipHomeAsImplicitRoot(filepath.Join(home, "removed")) {
			t.Error("skipHomeAsImplicitRoot() = true for a working directory that does not resolve, want false")
		}
	})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := userHomeDir
			userHomeDir = tt.home
			t.Cleanup(func() { userHomeDir = original })

			workspace := t.TempDir()
			if skipHomeAsImplicitRoot(workspace) {
				t.Error("skipHomeAsImplicitRoot() = true, want the working directory kept")
			}
		})
	}
}

// TestSkipHomeAsImplicitRoot_ResolvesTheWorkingDirectoryThroughSymlinks
// verifies that both sides of the comparison are canonical paths.
//
// A server started through a symlink to the home directory is still running in
// the home directory, and keeping it as an implicit allow-list root there is
// exactly what this check exists to prevent: it would put ~/.ssh, ~/.aws and
// this server's own ~/.gitlab-mcp-server.env within reach of a caller-supplied
// file_path.
func TestSkipHomeAsImplicitRoot_ResolvesTheWorkingDirectoryThroughSymlinks(t *testing.T) {
	home := t.TempDir()
	link := filepath.Join(t.TempDir(), "home-link")
	if err := os.Symlink(home, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	original := userHomeDir
	userHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { userHomeDir = original })

	if !skipHomeAsImplicitRoot(link) {
		t.Errorf("skipHomeAsImplicitRoot(%q) = false, want true: it resolves to the home directory %q", link, home)
	}
}

// TestHTTPTransportConfigured verifies how the default local-filesystem policy
// reads the process arguments: the server is remote-facing when --http is
// present in any of the forms Go's flag package accepts, and local otherwise.
func TestHTTPTransportConfigured(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "an empty argument list is stdio", args: nil},
		{name: "no arguments is stdio", args: []string{"gitlab-mcp-server"}},
		{name: "a positional argument before the flag is passed over", args: []string{"gitlab-mcp-server", "serve", "--http"}, want: true},
		{name: "single dash http", args: []string{"gitlab-mcp-server", "-http"}, want: true},
		{name: "double dash http", args: []string{"gitlab-mcp-server", "--http"}, want: true},
		{name: "explicit true value", args: []string{"gitlab-mcp-server", "--http=true"}, want: true},
		{name: "explicit false value", args: []string{"gitlab-mcp-server", "--http=false"}},
		{name: "a value that is not a boolean is not http", args: []string{"gitlab-mcp-server", "--http=maybe"}},
		{name: "http-addr alone does not enable http", args: []string{"gitlab-mcp-server", "--http-addr=:8080"}},
		{name: "arguments after the terminator are not flags", args: []string{"gitlab-mcp-server", "--", "--http"}},
		{name: "test binary flags are stdio", args: []string{"toolutil.test", "-test.timeout=10m", "-test.v=true"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := httpTransportConfigured(tt.args); got != tt.want {
				t.Errorf("httpTransportConfigured(%q) = %t, want %t", tt.args, got, tt.want)
			}
		})
	}
}

// TestLocalFilesystemAllowedFor_FollowsTheTransport verifies the inference the
// process makes at start: local paths are honored for a stdio start and
// refused for an HTTP one.
func TestLocalFilesystemAllowedFor_FollowsTheTransport(t *testing.T) {
	if !localFilesystemAllowedFor([]string{"gitlab-mcp-server"}) {
		t.Error("localFilesystemAllowedFor(stdio) = false, want true")
	}
	if localFilesystemAllowedFor([]string{"gitlab-mcp-server", "--http"}) {
		t.Error("localFilesystemAllowedFor(--http) = true, want false")
	}
}

// modeOnlyInfo is a FileInfo carrying only a mode, for a judgement that reads
// nothing else.
type modeOnlyInfo struct {
	os.FileInfo
	mode os.FileMode
}

// Mode returns the mode the case gives.
func (i modeOnlyInfo) Mode() os.FileMode { return i.mode }

// replaceForTest sets a package seam for the rest of the test and restores it
// afterwards. A test calling it must not run in parallel, since the seam is
// shared by every caller in the package.
func replaceForTest[T any](t *testing.T, seam *T, value T) {
	t.Helper()
	previous := *seam
	*seam = value
	t.Cleanup(func() { *seam = previous })
}

// errRaced stands in for the answer a file system gives when the file a path
// named was removed after the path was resolved and checked.
var errRaced = errors.New("the file went away after it was checked")

// TestOpenAndValidateFile_TheFileChangesAfterItWasResolved verifies each check
// the open repeats refuses what a race leaves behind, closing whatever it had
// opened: the file removed before the Lstat, and, once the path passed every
// check, a descriptor whose own stat fails, one naming a directory, and one
// naming a file larger than the limit, which is what a swap between the Lstat
// and the open hands back. No input can schedule the race, so the seams stand
// in for it, and each case says which check caught it.
func TestOpenAndValidateFile_TheFileChangesAfterItWasResolved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.bin")
	if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	larger := filepath.Join(dir, "larger.bin")
	if err := os.WriteFile(larger, []byte("a good deal more data"), 0o600); err != nil {
		t.Fatal(err)
	}
	closed, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = closed.Close(); err != nil {
		t.Fatal(err)
	}

	t.Run("removed before the lstat", func(t *testing.T) {
		replaceForTest(t, &lstatResolved, func(string) (os.FileInfo, error) { return nil, errRaced })
		if _, _, openErr := OpenAndValidateFile(path, 0); !errors.Is(openErr, errRaced) || !strings.Contains(openErr.Error(), "stat ") {
			t.Errorf("OpenAndValidateFile() error = %v, want the stat failure", openErr)
		}
	})
	// The open's own refusal, on every platform (issue 1212): the tests that
	// make a real open fail need permission bits Windows does not enforce or a
	// descriptor limit only Unix sets.
	t.Run("removed before the open", func(t *testing.T) {
		replaceForTest(t, &openResolved, func(string) (*os.File, error) { return nil, errRaced })
		if f, info, openErr := OpenAndValidateFile(path, 0); f != nil || info != nil || !errors.Is(openErr, errRaced) || !strings.HasPrefix(openErr.Error(), "open ") {
			t.Errorf("OpenAndValidateFile() = %v, %v, %v; want no file and the open failure", f, info, openErr)
		}
	})
	for _, tt := range []struct {
		name   string
		opened func(string) (*os.File, error)
		want   string
	}{
		{name: "a descriptor whose stat fails", opened: func(string) (*os.File, error) { return closed, nil }, want: "stat "},
		{name: "a directory in its place", opened: func(string) (*os.File, error) { return os.Open(dir) }, want: "is not a regular file"},
		{name: "a larger file in its place", opened: func(string) (*os.File, error) { return os.Open(larger) }, want: "exceeds maximum allowed size of 4 bytes"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var handed *os.File
			replaceForTest(t, &openResolved, func(name string) (*os.File, error) {
				f, openErr := tt.opened(name)
				handed = f
				return f, openErr
			})
			f, info, openErr := OpenAndValidateFile(path, 4)
			if f != nil || info != nil || openErr == nil || !strings.Contains(openErr.Error(), tt.want) {
				t.Fatalf("OpenAndValidateFile() = %v, %v, %v; want no file and an error saying %q", f, info, openErr, tt.want)
			}
			// The descriptor the race handed back is closed, not leaked: a
			// second close reports it already was.
			if closeErr := handed.Close(); !errors.Is(closeErr, os.ErrClosed) {
				t.Errorf("the refused descriptor was left open: Close() = %v", closeErr)
			}
		})
	}
}

// TestCanonicalizeThroughExistingAncestor_NoAncestorExists verifies the walk
// toward the root stops at the root and says so, rather than climbing for
// ever, when not even the root resolves: the one file system that answers
// every ancestor as missing is one the seam stands in for.
func TestCanonicalizeThroughExistingAncestor_NoAncestorExists(t *testing.T) {
	replaceForTest(t, &evalAncestorSymlinks, func(string) (string, error) { return "", fs.ErrNotExist })
	path := filepath.Join(t.TempDir(), "nested", "out.bin")
	_, err := canonicalizeThroughExistingAncestor(path)
	if err == nil || !strings.Contains(err.Error(), "no existing ancestor directory for "+path) {
		t.Errorf("canonicalizeThroughExistingAncestor() error = %v, want the walk to stop at the root", err)
	}
}

// TestCanonicalizeThroughExistingAncestor_ANameNoSystemCallTakes_StopsTheWalk
// verifies the walk climbs only past an ancestor that is absent, and stops at
// one whose resolution failed for any other reason, on every platform.
//
// Climbing past such an ancestor would rejoin a tail nothing ever examined
// below whatever ancestor did resolve. The realistic case, a path through a
// regular file, stops the walk on POSIX only: Windows answers it as not found,
// so the walk climbs there and joinBelowDirectory refuses it instead, and
// nothing on Windows evaluated the stop (issue 1212). A NUL byte is refused by
// Go's syscall package on every system before the kernel is asked, with
// EINVAL, so the resolution fails the same way on all three. The error is
// matched by identity, since a walk that took it for an absent ancestor would
// climb to the temporary directory and succeed.
func TestCanonicalizeThroughExistingAncestor_ANameNoSystemCallTakes_StopsTheWalk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nul\x00name", "out.bin")
	got, err := canonicalizeThroughExistingAncestor(path)
	if !errors.Is(err, syscall.EINVAL) {
		t.Fatalf("canonicalizeThroughExistingAncestor() = %q, %v; want the resolution's own EINVAL", got, err)
	}
	if got != "" {
		t.Errorf("canonicalizeThroughExistingAncestor() = %q beside the error, want the empty string", got)
	}
}

// TestCanonicalImportArchivePath_TheArchiveGoesAwayAfterItWasResolved verifies
// the stat that follows the archive's resolution reports the archive removed
// in between, rather than judging a file no longer there.
func TestCanonicalImportArchivePath_TheArchiveGoesAwayAfterItWasResolved(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "export.tar.gz")
	if err := os.WriteFile(archive, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(archive)
	if err != nil {
		t.Fatal(err)
	}
	replaceForTest(t, &lstatResolved, func(name string) (os.FileInfo, error) {
		if name == canonical {
			return nil, errRaced
		}
		return os.Lstat(name)
	})
	if _, err = CanonicalImportArchivePath(archive); !errors.Is(err, errRaced) || !strings.Contains(err.Error(), "stat archive") {
		t.Errorf("CanonicalImportArchivePath() error = %v, want the archive's stat failure", err)
	}
}

// TestCanonicalImportArchivePath_ALeafSwappedForASymlink_IsRefused verifies
// the stat that follows the archive's resolution does not follow a symlink
// found at the leaf, which was swapped in after the resolution: following it
// would record the file it names as the one checked, and on a platform with
// no O_NOFOLLOW the open would follow it too and os.SameFile would pass. The
// stat seam reports what Lstat reports for such a swap, so the case runs on
// every platform, Windows included, where making a symlink needs a privilege.
func TestCanonicalImportArchivePath_ALeafSwappedForASymlink_IsRefused(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "export.tar.gz")
	if err := os.WriteFile(archive, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(archive)
	if err != nil {
		t.Fatal(err)
	}
	replaceForTest(t, &lstatResolved, func(name string) (os.FileInfo, error) {
		info, statErr := os.Lstat(name)
		if statErr != nil || name != canonical {
			return info, statErr
		}
		return symlinkInfo{info}, nil
	})
	if _, err = CanonicalImportArchivePath(archive); err == nil || !strings.Contains(err.Error(), "is not a regular file") {
		t.Errorf("CanonicalImportArchivePath() error = %v, want the not-a-regular-file refusal", err)
	}
}

// symlinkInfo reports the file it wraps as a symlink, which is what Lstat
// answers for a leaf swapped for one.
type symlinkInfo struct{ os.FileInfo }

// Mode is the wrapped file's mode with the symlink bit set.
func (s symlinkInfo) Mode() os.FileMode { return s.FileInfo.Mode() | os.ModeSymlink }

// TestOpenImportArchive_ADirectorySwappedAboveIt_IsRefused verifies an
// archive whose descriptor names a file outside the allowed import directories
// is refused and closed, which only a directory above it swapped for a symlink
// or a junction between the checks and the open brings about, and that a
// platform that cannot name the file, or a descriptor it cannot read, is
// answered as such. No input can schedule the swap, so the seam stands in for
// what the descriptor reports.
func TestOpenImportArchive_ADirectorySwappedAboveIt_IsRefused(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "export.tar.gz")
	if err := os.WriteFile(archive, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.VolumeName(dir) + filepath.Join(string(filepath.Separator), "nowhere-allowed", "export.tar.gz")
	cases := []struct {
		name    string
		opened  func(*os.File) (string, bool, error)
		wantErr string
	}{
		{
			name:    "the descriptor names a file outside the roots",
			opened:  func(*os.File) (string, bool, error) { return outside, true, nil },
			wantErr: "is outside allowed import directories",
		},
		{
			name:    "the descriptor cannot be read",
			opened:  func(*os.File) (string, bool, error) { return "", false, errRaced },
			wantErr: "resolve opened archive",
		},
		{
			name:   "the platform cannot name the file",
			opened: func(*os.File) (string, bool, error) { return "", false, nil },
		},
		{
			name: "the descriptor names the archive itself",
			opened: func(f *os.File) (string, bool, error) {
				canonical, err := filepath.EvalSymlinks(f.Name())
				return canonical, true, err
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var held *os.File
			replaceForTest(t, &openedPath, func(f *os.File) (string, bool, error) {
				held = f
				return tc.opened(f)
			})
			// The root is named through openedPath as well, which here answers
			// for the archive alone. A descriptor that cannot be read leaves
			// the archive to the volume its root is on, which here is another.
			replaceForTest(t, &readRoot, unnamedRootOnVolume(1))
			replaceForTest(t, &onRootVolume, func(*os.File, uint32) (bool, error) { return false, nil })
			f, err := OpenImportArchive(archive)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("OpenImportArchive() error = %v, want the archive", err)
				}
				_ = f.Close()
				return
			}
			if f != nil || err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("OpenImportArchive() = %v, %v; want no file and an error carrying %q", f, err, tc.wantErr)
			}
			// A second Close reports os.ErrClosed on every platform, where a
			// Stat of a closed file reports an invalid handle on Windows.
			if closeErr := held.Close(); !errors.Is(closeErr, os.ErrClosed) {
				t.Errorf("closing the refused descriptor again = %v, want it already closed", closeErr)
			}
		})
	}
}

// TestOpenAndValidateFile_ADirectorySwappedAboveIt_IsRefused verifies an
// upload whose descriptor names a file outside the allowed upload directories
// is refused and closed, which only a directory above it swapped for a symlink
// or a junction between the checks and the open brings about, and that a
// platform that cannot name the file, or a descriptor it cannot read, is
// answered as such. No input can schedule the swap, so the seam stands in for
// what the descriptor reports; [TestOpenAndValidateFile_ARealSwapAboveIt_IsRefused]
// makes the swap itself.
func TestOpenAndValidateFile_ADirectorySwappedAboveIt_IsRefused(t *testing.T) {
	dir := t.TempDir()
	upload := filepath.Join(dir, "upload.bin")
	if err := os.WriteFile(upload, []byte("upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.VolumeName(dir) + filepath.Join(string(filepath.Separator), "nowhere-allowed", "upload.bin")
	cases := []struct {
		name    string
		opened  func(*os.File) (string, bool, error)
		wantErr string
	}{
		{
			name:    "the descriptor names a file outside the roots",
			opened:  func(*os.File) (string, bool, error) { return outside, true, nil },
			wantErr: "was replaced after it was checked: the file opened, " + outside + ", is outside allowed directories",
		},
		{
			name:    "the descriptor cannot be read",
			opened:  func(*os.File) (string, bool, error) { return "", false, errRaced },
			wantErr: "resolve opened file",
		},
		{
			name:   "the platform cannot name the file",
			opened: func(*os.File) (string, bool, error) { return "", false, nil },
		},
		{
			name: "the descriptor names the upload itself",
			opened: func(f *os.File) (string, bool, error) {
				canonical, err := filepath.EvalSymlinks(f.Name())
				return canonical, true, err
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var held *os.File
			replaceForTest(t, &openedPath, func(f *os.File) (string, bool, error) {
				held = f
				return tc.opened(f)
			})
			// The root is named through openedPath as well, which here answers
			// for the upload alone. A descriptor that cannot be read leaves
			// the upload to the volume its root is on, which here is another.
			replaceForTest(t, &readRoot, unnamedRootOnVolume(1))
			replaceForTest(t, &onRootVolume, func(*os.File, uint32) (bool, error) { return false, nil })
			f, info, err := OpenAndValidateFile(upload, 0)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("OpenAndValidateFile() error = %v, want the upload", err)
				}
				_ = f.Close()
				return
			}
			if f != nil || info != nil || err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("OpenAndValidateFile() = %v, %v, %v; want no file and an error carrying %q", f, info, err, tc.wantErr)
			}
			if closeErr := held.Close(); !errors.Is(closeErr, os.ErrClosed) {
				t.Errorf("closing the refused descriptor again = %v, want it already closed", closeErr)
			}
		})
	}
}

// TestOpenedOutsideRoots_ARootTheDescriptorNamesElsewhere_IsHeldByThatName
// verifies a file is held to each allowed directory under the name a
// descriptor of that directory gives as well as under the name its path
// resolves to. A subst drive or a mapped network drive on Windows is the case:
// GetFinalPathNameByHandle names the file on the drive the letter stands for,
// which no root resolved through filepath.EvalSymlinks starts with, so an
// upload from such a drive would be refused although it never left its root.
// The seams stand in for the two names, which only Windows gives apart; the
// Windows half makes a real subst drive.
func TestOpenedOutsideRoots_ARootTheDescriptorNamesElsewhere_IsHeldByThatName(t *testing.T) {
	root := filepath.VolumeName(t.TempDir()) + filepath.Join(string(filepath.Separator), "letter", "uploads")
	onDrive := filepath.VolumeName(root) + filepath.Join(string(filepath.Separator), "drive", "uploads")
	cases := []struct {
		name        string
		opened      string
		rootNamed   string
		wantOutside bool
	}{
		{
			name:   "the file lies below the root under the name its path resolves to",
			opened: filepath.Join(root, "upload.bin"),
		},
		{
			name:      "the file lies below the root under the name the root's descriptor gives",
			opened:    filepath.Join(onDrive, "upload.bin"),
			rootNamed: onDrive,
		},
		{
			name:        "the root's descriptor cannot be named",
			opened:      filepath.Join(onDrive, "upload.bin"),
			wantOutside: true,
		},
		{
			name:        "the file lies outside the root under both names",
			opened:      filepath.Join(filepath.Dir(onDrive), "elsewhere", "upload.bin"),
			rootNamed:   onDrive,
			wantOutside: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			replaceForTest(t, &openedPath, func(*os.File) (string, bool, error) { return tc.opened, true, nil })
			replaceForTest(t, &readRoot, func(r string) heldRoot { return heldRoot{path: r, named: tc.rootNamed} })
			opened, outside, err := openedOutsideRoots(nil, filepath.Join(root, "upload.bin"), holdRoots([]string{root}))
			if err != nil || opened != tc.opened || outside != tc.wantOutside {
				t.Errorf("openedOutsideRoots() = %q, %v, %v; want %q, %v, nil", opened, outside, err, tc.opened, tc.wantOutside)
			}
		})
	}
}

// errVolumeCannotName stands for the error a Windows volume whose driver does
// not implement GetFinalPathNameByHandle answers it with.
var errVolumeCannotName = errors.New("incorrect function")

// errVolumeUntoldForTest stands for a volume whose serial number cannot be
// read for the file or the root.
var errVolumeUntoldForTest = errors.New("the volume cannot be read")

// unnamedRootOnVolume stands in for [holdRoot] on a volume that cannot name a
// handle: the root it reads names nothing, and lies on the volume whose serial
// number is serial.
func unnamedRootOnVolume(serial uint32) func(string) heldRoot {
	return func(r string) heldRoot { return heldRoot{path: r, serial: serial} }
}

// TestOpenedOutsideRoots_AVolumeThatCannotNameAHandle_AsksTheRoot verifies a
// file whose descriptor its volume cannot name is refused when an allowed
// directory holding its path can be named, since the file then left that
// directory's volume. When none can, the file is held by the checks on its
// path alone only if it lies on the volume one of them told when the roots
// were held, and refused when it lies on another volume that cannot name a
// handle either, when its own volume cannot be told, or when no holding root
// told its volume then, which is never asked again. A root that does not hold
// the path is not asked. Only Windows answers the naming with an error,
// through a RAM disk, a virtual or network driver or a volume mounted at a
// folder, none of which a runner has, so the seams stand in for the volumes;
// [TestOpenAndValidateFile_OnARAMDiskWhoseRootIsSwappedAfterTheHold_IsRefused]
// mounts them where ImDisk is installed.
func TestOpenedOutsideRoots_AVolumeThatCannotNameAHandle_AsksTheRoot(t *testing.T) {
	base := filepath.VolumeName(t.TempDir()) + string(filepath.Separator)
	root := filepath.Join(base, "ramdisk", "temp")
	inner := filepath.Join(root, "inner")
	other := filepath.Join(base, "elsewhere")
	upload := filepath.Join(inner, "upload.bin")
	serials := map[string]uint32{root: 1, inner: 2, other: 3}
	onVolumes := func(r string) heldRoot { return heldRoot{path: r, serial: serials[r]} }
	// A root whose volume was not told carries a serial no file is on, so a
	// comparison asked of it is caught below rather than read as a refusal.
	const untoldSerial = 0xBAD
	untoldAtHold := func(untold string) func(string) heldRoot {
		return func(r string) heldRoot {
			held := onVolumes(r)
			if r == untold {
				held.serial, held.serialErr = untoldSerial, errVolumeUntoldForTest
			}
			return held
		}
	}
	cases := []struct {
		name       string
		roots      []string
		held       func(string) heldRoot
		fileSerial uint32
		fileErr    error
		wantErr    string
	}{
		{
			name:       "the root holding the path cannot be named and the file is on its volume",
			roots:      []string{root},
			held:       onVolumes,
			fileSerial: serials[root],
		},
		{
			name:       "the root holding the path cannot be named and the file is on another volume",
			roots:      []string{root},
			held:       onVolumes,
			fileSerial: serials[other],
			wantErr:    "is not on the volume of an allowed directory holding its path",
		},
		{
			name:    "the root holding the path cannot be named and the file's volume cannot be told",
			roots:   []string{root},
			held:    onVolumes,
			fileErr: errVolumeUntoldForTest,
			wantErr: "its volume cannot be told from that of the allowed directory " + root + ": ",
		},
		{
			name:       "the root holding the path told no volume when the roots were held",
			roots:      []string{root},
			held:       untoldAtHold(root),
			fileSerial: 0,
			wantErr:    "allowed directory " + root + ", whose volume was not told when the allowed directories were read",
		},
		{
			name:       "the volume of one holding root was not told and the file is on the other's",
			roots:      []string{root, inner},
			held:       untoldAtHold(root),
			fileSerial: serials[inner],
		},
		{
			name:       "the root holding the path can be named",
			roots:      []string{root},
			held:       func(r string) heldRoot { return heldRoot{path: r, named: r, serial: serials[r]} },
			fileSerial: serials[root],
			wantErr:    "allowed directory " + root + " holding its path can be",
		},
		{
			name:  "only a root that does not hold the path can be named",
			roots: []string{other, root},
			held: func(r string) heldRoot {
				held := onVolumes(r)
				if r == other {
					held.named = r
				}
				return held
			},
			fileSerial: serials[root],
		},
		{
			name:       "no root holds the path",
			roots:      []string{other},
			held:       onVolumes,
			fileSerial: serials[other],
			wantErr:    "is not on the volume of an allowed directory holding its path",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			replaceForTest(t, &openedPath, func(*os.File) (string, bool, error) { return "", false, errVolumeCannotName })
			replaceForTest(t, &readRoot, tc.held)
			replaceForTest(t, &onRootVolume, fileOnVolume(t, tc.fileSerial, tc.fileErr, untoldSerial))
			opened, outside, err := openedOutsideRoots(nil, upload, holdRoots(tc.roots))
			if opened != "" || outside {
				t.Errorf("openedOutsideRoots() = %q, %v; want nothing named and not outside", opened, outside)
			}
			if tc.wantErr == "" {
				if err != nil {
					t.Errorf("openedOutsideRoots() error = %v, want the file held by its path", err)
				}
				return
			}
			if !errors.Is(err, errVolumeCannotName) || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("openedOutsideRoots() error = %v, want one carrying the volume's answer and %q", err, tc.wantErr)
			}
		})
	}
}

// fileOnVolume stands in for [onRootVolume] with a file on the volume whose
// serial number is fileSerial, or whose volume answers fileErr, and reports a
// comparison asked of untold, the serial a root carries when its volume was
// not told when the roots were held, which must refuse without asking.
func fileOnVolume(t *testing.T, fileSerial uint32, fileErr error, untold uint32) func(*os.File, uint32) (bool, error) {
	t.Helper()
	return func(_ *os.File, rootSerial uint32) (bool, error) {
		if rootSerial == untold {
			t.Errorf("the file's volume was compared with that of a root whose volume was not told when the roots were held; want it refused without asking")
		}
		if fileErr != nil {
			return false, fileErr
		}
		return rootSerial == fileSerial, nil
	}
}

// TestOpenAndValidateFile_AVolumeThatCannotNameIt_IsRefusedFromANamingRoot
// verifies an upload and an import archive whose descriptors their volume
// cannot name are refused with that reason when the root holding their paths
// can be named, the junction onto another volume the check after the open is
// there for.
func TestOpenAndValidateFile_AVolumeThatCannotNameIt_IsRefusedFromANamingRoot(t *testing.T) {
	dir := t.TempDir()
	pointTempDirAt(t, dir)
	t.Setenv(UploadDirAllowlistEnv, "")
	t.Setenv(ImportArchiveAllowlistEnv, "")
	cases := []struct {
		name string
		leaf string
		open func(path string) (*os.File, error)
		want string
	}{
		{
			name: "an upload",
			leaf: "upload.bin",
			open: func(path string) (*os.File, error) {
				f, _, err := OpenAndValidateFile(path, 0)
				return f, err
			},
			want: "resolve opened file",
		},
		{name: "an import archive", leaf: "export.tar.gz", open: OpenImportArchive, want: "resolve opened archive"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.leaf)
			if err := os.WriteFile(path, []byte("on a volume"), 0o600); err != nil {
				t.Fatal(err)
			}
			replaceForTest(t, &openedPath, func(*os.File) (string, bool, error) { return "", false, errVolumeCannotName })
			replaceForTest(t, &readRoot, func(r string) heldRoot { return heldRoot{path: r, named: r} })
			f, err := tc.open(path)
			if f != nil {
				_ = f.Close()
				t.Fatalf("open handed over %s, want it refused", f.Name())
			}
			if !errors.Is(err, errVolumeCannotName) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("open error = %v, want %q carrying the volume's answer", err, tc.want)
			}
		})
	}
}

// TestHoldRoot_NamesTheDirectoryItOpens verifies an allowed directory is
// named as a descriptor of it names it, where the platform can say, which is
// the name its path resolves to when no drive letter stands for another, and
// that a directory that cannot be opened, or whose descriptor [openedPath]
// cannot name or cannot read, names nothing; a directory that cannot be
// opened tells no volume either.
func TestHoldRoot_NamesTheDirectoryItOpens(t *testing.T) {
	dir := t.TempDir()
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	// The missing root lies under the resolved directory, as an allowed
	// directory does: macOS's temp directory lies under /var, a symlink to
	// /private/var, which the walk of a root's names refuses before it
	// reaches the missing name.
	missing := holdRoot(filepath.Join(canonical, "missing"))
	if missing.named != "" || !errors.Is(missing.serialErr, os.ErrNotExist) {
		t.Errorf("holdRoot(missing) = %+v; want nothing named and no volume told, for the directory is not there", missing)
	}
	if missing.path != filepath.Join(canonical, "missing") {
		t.Errorf("holdRoot(missing).path = %q, want the root's path", missing.path)
	}
	unnamed := []struct {
		name   string
		opened func(*os.File) (string, bool, error)
	}{
		{
			name:   "the descriptor cannot be named",
			opened: func(*os.File) (string, bool, error) { return "", false, nil },
		},
		{
			name:   "the descriptor cannot be read",
			opened: func(*os.File) (string, bool, error) { return canonical, false, errRaced },
		},
		{
			name:   "the name is one the platform does not vouch for",
			opened: func(*os.File) (string, bool, error) { return canonical, false, nil },
		},
		{
			name:   "the name came with an error",
			opened: func(*os.File) (string, bool, error) { return canonical, true, errRaced },
		},
	}
	held := holdRoot(canonical)
	for _, tc := range unnamed {
		t.Run(tc.name, func(t *testing.T) {
			replaceForTest(t, &openedPath, tc.opened)
			// A root no handle can name, a RAM disk's, still tells the volume
			// its handle lies on, which is what a file on it is held to.
			got := holdRoot(canonical)
			if got.named != "" || got.serial != held.serial || (got.serialErr == nil) != (held.serialErr == nil) {
				t.Errorf("holdRoot() = %+v; want nothing named and the volume %+v told", got, held)
			}
		})
	}
	if held.named == "" {
		if descriptorPathNamesFiles() {
			t.Errorf("holdRoot() named nothing on %s, want the directory named", runtime.GOOS)
		}
		return
	}
	if !strings.EqualFold(held.named, canonical) {
		t.Errorf("holdRoot().named = %q, want %q", held.named, canonical)
	}
}

// TestOpenAndValidateFile_ARootSwappedAfterTheHold_IsHeldToTheVolumeReadThen
// verifies the volume a file no handle can name is held to is the one a handle
// of its allowed directory told when the roots were held, before the file's
// path resolved, and not one read when the file is checked. The root is
// swapped, between the path's resolution and the stat, for a junction onto a
// second volume that cannot name a handle either, where the file of the same
// name lies: a root read again then would tell that volume, and the file
// there would pass. An upload that never leaves the root is accepted. Only
// Windows has such volumes, so the seams stand in for them; a root read after
// the hold answers the swapped volume, which is what tells a second reading
// apart.
// [TestOpenAndValidateFile_OnARAMDiskWhoseRootIsSwappedAfterTheHold_IsRefused]
// makes the swap on two RAM disks where ImDisk is installed.
func TestOpenAndValidateFile_ARootSwappedAfterTheHold_IsHeldToTheVolumeReadThen(t *testing.T) {
	const rootVolume, swappedVolume = 7, 9
	cases := []struct {
		name       string
		swap       bool
		wantErr    string
		fileSerial uint32
	}{
		{name: "the upload stays in the root", fileSerial: rootVolume},
		{
			name:       "the root is swapped for a junction onto another such volume",
			swap:       true,
			fileSerial: swappedVolume,
			wantErr:    "is not on the volume of an allowed directory holding its path",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upload := uploadInTheOnlyRoot(t, t.TempDir())
			canonical, err := filepath.EvalSymlinks(upload)
			if err != nil {
				t.Fatal(err)
			}
			volume := uint32(rootVolume)
			replaceForTest(t, &readRoot, func(r string) heldRoot { return heldRoot{path: r, serial: volume} })
			replaceForTest(t, &lstatResolved, func(name string) (os.FileInfo, error) {
				if tc.swap && name == canonical {
					volume = swappedVolume
				}
				return os.Lstat(name)
			})
			replaceForTest(t, &openedPath, func(*os.File) (string, bool, error) { return "", false, errVolumeCannotName })
			replaceForTest(t, &onRootVolume, func(_ *os.File, rootSerial uint32) (bool, error) {
				return rootSerial == tc.fileSerial, nil
			})
			f, _, err := OpenAndValidateFile(upload, 0)
			uploadAnswered(t, f, err, tc.wantErr)
			if tc.wantErr != "" && !errors.Is(err, errVolumeCannotName) {
				t.Errorf("OpenAndValidateFile() error = %v, want it carrying the volume's answer", err)
			}
		})
	}
}

// uploadInTheOnlyRoot makes dir the only allowed upload root, the temp
// directory, writes upload.bin in it and returns that file's path.
func uploadInTheOnlyRoot(t *testing.T, dir string) string {
	t.Helper()
	pointTempDirAt(t, dir)
	t.Setenv(UploadDirAllowlistEnv, "")
	upload := filepath.Join(dir, "upload.bin")
	if err := os.WriteFile(upload, []byte("checked"), 0o600); err != nil {
		t.Fatal(err)
	}
	return upload
}

// uploadAnswered closes f, what [OpenAndValidateFile] handed over, and
// verifies it answered with the upload when wantErr is empty, and otherwise
// with no file and an error carrying wantErr.
func uploadAnswered(t *testing.T, f *os.File, err error, wantErr string) {
	t.Helper()
	handedOver := f != nil
	if handedOver {
		_ = f.Close()
	}
	if wantErr == "" {
		if !handedOver || err != nil {
			t.Errorf("OpenAndValidateFile() handed over a file = %v, error = %v; want the upload and no error", handedOver, err)
		}
		return
	}
	if handedOver || err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Errorf("OpenAndValidateFile() handed over a file = %v, error = %v; want no file and an error carrying %q", handedOver, err, wantErr)
	}
}

// TestOpenAndValidateFile_ARealSwapAboveIt_IsRefused verifies an upload and
// an import archive whose directory, or the allowed root above it, is
// swapped, after the path was resolved and before it is opened, for a symlink
// (a junction on Windows) to a directory outside the allowed roots holding a
// file of the same name are refused, through the real stat, the real open and
// the real descriptor name. The open follows no symlink at the leaf only, so
// it reaches the other file; for the archive the stat is taken through the
// swapped directory as well, so os.SameFile compares that file with itself
// and only the descriptor's name can tell. A swapped root is the case that
// needs the roots read, and named by a descriptor, before the path resolved:
// named again after the open, the root names where the link leads, and the
// file found there would lie inside it. The temp directory is pointed at a
// directory of its own so the other one lies outside every root.
func TestOpenAndValidateFile_ARealSwapAboveIt_IsRefused(t *testing.T) {
	if !descriptorPathNamesFiles() {
		t.Skipf("%s cannot name the file a descriptor holds", runtime.GOOS)
	}
	cases := []struct {
		name string
		leaf string
		open func(path string) (*os.File, error)
		want string
	}{
		{
			name: "an upload",
			leaf: "upload.bin",
			open: func(path string) (*os.File, error) {
				f, _, err := OpenAndValidateFile(path, 0)
				return f, err
			},
			want: "was replaced after it was checked",
		},
		{
			name: "an import archive",
			leaf: "export.tar.gz",
			open: OpenImportArchive,
			want: "is outside allowed import directories",
		},
	}
	for _, tc := range cases {
		for _, swapRoot := range []bool{false, true} {
			swapped := "its directory"
			if swapRoot {
				swapped = "the allowed root"
			}
			t.Run(tc.name+" under "+swapped, func(t *testing.T) {
				path := swapItsDirectoryBeforeTheStat(t, tc.leaf, swapRoot)
				f, err := tc.open(path)
				if f != nil {
					_ = f.Close()
					t.Fatalf("open handed over %s, want what the swap reached refused", f.Name())
				}
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("open error = %v, want one saying %q", err, tc.want)
				}
			})
		}
	}
}

// swapItsDirectoryBeforeTheStat makes a file named leaf in a directory of the
// only allowed root, the temp directory pointed at "allowed", and a file of
// the same name in a directory of the same name beside that root, and returns
// the first one's path. The stat that follows the path's resolution swaps the
// file's directory, or the root itself when swapRoot is set, for a link to
// its counterpart beside the root first, which is the window a local user able
// to write in the root, or beside it, has.
func swapItsDirectoryBeforeTheStat(t *testing.T, leaf string, swapRoot bool) string {
	t.Helper()
	base := t.TempDir()
	allowed := filepath.Join(base, "allowed")
	swapped := filepath.Join(allowed, "dir")
	elsewhere := filepath.Join(base, "elsewhere", "dir")
	path := filepath.Join(swapped, leaf)
	writeIn := func(dir, content string) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, leaf), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeIn(swapped, "checked")
	writeIn(elsewhere, "secret!")
	pointTempDirAt(t, allowed)
	t.Setenv(UploadDirAllowlistEnv, "")
	t.Setenv(ImportArchiveAllowlistEnv, "")
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	replaceForTest(t, &lstatResolved, func(name string) (os.FileInfo, error) {
		if name == canonical {
			dir, target := filepath.Dir(name), elsewhere
			if swapRoot {
				dir, target = filepath.Dir(dir), filepath.Dir(elsewhere)
			}
			if swapErr := errors.Join(os.Rename(dir, dir+"-moved"), linkDirectory(t, target, dir)); swapErr != nil {
				t.Errorf("swap %s for a link to %s: %v", dir, target, swapErr)
			}
		}
		return os.Lstat(name)
	})
	return path
}

// descriptorPathNamesFiles reports whether this platform has a descriptorPath
// that names the file a descriptor holds.
func descriptorPathNamesFiles() bool {
	switch runtime.GOOS {
	case "linux", "darwin", "windows":
		return true
	default:
		return false
	}
}

// TestDescriptorPath_NamesTheFileItHolds verifies descriptorPath names the
// file an open descriptor holds as filepath.EvalSymlinks names it, where the
// platform can say (Linux, macOS and Windows), so the roots it is held to
// compare, and that a closed descriptor names nothing on any platform.
func TestDescriptorPath_NamesTheFileItHolds(t *testing.T) {
	t.Run("a closed descriptor names nothing", func(t *testing.T) {
		f, err := os.Create(filepath.Join(t.TempDir(), "closed.tar.gz"))
		if err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		if name, known, _ := descriptorPath(f); known || name != "" {
			t.Errorf("descriptorPath(closed) = %q, %v; want nothing named", name, known)
		}
	})

	archive := filepath.Join(t.TempDir(), "export.tar.gz")
	if err := os.WriteFile(archive, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(archive)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	name, known, err := descriptorPath(f)
	if err != nil {
		t.Fatalf("descriptorPath() error = %v", err)
	}
	if !known {
		if descriptorPathNamesFiles() {
			t.Errorf("descriptorPath() known = false on %s, want the file named", runtime.GOOS)
		}
		return
	}
	if !strings.EqualFold(name, canonical) {
		t.Errorf("descriptorPath() = %q, want %q", name, canonical)
	}
}

// TestOpenImportArchive_OpensTheFileItChecked verifies an archive that passes
// every check is opened under its canonical path and reads whole, and that a
// path the checks refuse is refused with nothing opened.
func TestOpenImportArchive_OpensTheFileItChecked(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "export.tar.gz")
	if err := os.WriteFile(archive, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(archive)
	if err != nil {
		t.Fatal(err)
	}

	f, err := OpenImportArchive(archive)
	if err != nil {
		t.Fatalf("OpenImportArchive() error: %v", err)
	}
	content, readErr := io.ReadAll(f)
	if err = errors.Join(readErr, f.Close()); err != nil {
		t.Fatalf("read the opened archive: %v", err)
	}
	if f.Name() != canonical || string(content) != "archive" {
		t.Errorf("OpenImportArchive() opened %q holding %q, want %q holding %q", f.Name(), content, canonical, "archive")
	}

	notArchive := filepath.Join(dir, "export.zip")
	if err = os.WriteFile(notArchive, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if f, err = OpenImportArchive(notArchive); f != nil || err == nil || !strings.Contains(err.Error(), "must use .tar.gz extension") {
		t.Errorf("OpenImportArchive(.zip) = %v, %v; want no file and the extension refusal", f, err)
	}
}

// TestOpenImportArchive_TheFileChangesAfterItWasChecked verifies the open
// holds what it opened to the file its path checks read, closing whatever it
// had opened when it refuses: the open failing, a descriptor whose own stat
// fails, another file in the checked one's place, and the checked file grown
// past the ceiling in between. No input can schedule the race, so the open
// seam stands in for it, and each case says which check caught it. The real
// swaps, a symlink and a FIFO at the leaf, are in file_utils_unix_test.go.
func TestOpenImportArchive_TheFileChangesAfterItWasChecked(t *testing.T) {
	original := GetUploadConfig()
	t.Cleanup(func() { SetUploadConfig(original.MaxFileSize) })
	SetUploadConfig(4)
	dir := t.TempDir()
	other := filepath.Join(dir, "other.tar.gz")
	if err := os.WriteFile(other, []byte("1234"), 0o600); err != nil {
		t.Fatal(err)
	}
	closed, err := os.Open(other)
	if err != nil {
		t.Fatal(err)
	}
	if err = closed.Close(); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name   string
		opened func(string) (*os.File, error)
		want   string
	}{
		{name: "a descriptor whose stat fails", opened: func(string) (*os.File, error) { return closed, nil }, want: "stat archive "},
		{name: "another file in its place", opened: func(string) (*os.File, error) { return os.Open(other) }, want: "was replaced after it was checked"},
		{name: "something not a regular file in its place", opened: func(string) (*os.File, error) { return os.Open(dir) }, want: "it is no longer a regular file"},
		{
			name: "the file grown past the ceiling",
			opened: func(name string) (*os.File, error) {
				w, openErr := os.OpenFile(name, os.O_APPEND|os.O_WRONLY, 0)
				if openErr != nil {
					return nil, openErr
				}
				_, writeErr := w.WriteString("5")
				if openErr = errors.Join(writeErr, w.Close()); openErr != nil {
					return nil, openErr
				}
				return os.Open(name)
			},
			want: "is 5 bytes, exceeds maximum allowed size of 4 bytes",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			archive := filepath.Join(t.TempDir(), "export.tar.gz")
			if writeErr := os.WriteFile(archive, []byte("1234"), 0o600); writeErr != nil {
				t.Fatal(writeErr)
			}
			var handed *os.File
			replaceForTest(t, &openResolved, func(name string) (*os.File, error) {
				f, openErr := tt.opened(name)
				handed = f
				return f, openErr
			})
			f, openErr := OpenImportArchive(archive)
			if f != nil || openErr == nil || !strings.Contains(openErr.Error(), tt.want) {
				t.Fatalf("OpenImportArchive() = %v, %v; want no file and an error saying %q", f, openErr, tt.want)
			}
			// The descriptor the race handed back is closed, not leaked: a
			// second close reports it already was.
			if closeErr := handed.Close(); !errors.Is(closeErr, os.ErrClosed) {
				t.Errorf("the refused descriptor was left open: Close() = %v", closeErr)
			}
		})
	}
	t.Run("the open fails", func(t *testing.T) {
		archive := filepath.Join(t.TempDir(), "export.tar.gz")
		if writeErr := os.WriteFile(archive, []byte("1234"), 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
		replaceForTest(t, &openResolved, func(string) (*os.File, error) { return nil, errRaced })
		if f, openErr := OpenImportArchive(archive); f != nil || !errors.Is(openErr, errRaced) || !strings.HasPrefix(openErr.Error(), "open archive ") {
			t.Errorf("OpenImportArchive() = %v, %v; want no file and the open failure", f, openErr)
		}
	})
}

// TestCanonicalDirPath_TheDirectoryGoesAwayAfterItWasResolved verifies the
// stat that follows a directory's resolution reports it removed in between.
func TestCanonicalDirPath_TheDirectoryGoesAwayAfterItWasResolved(t *testing.T) {
	replaceForTest(t, &statResolved, func(string) (os.FileInfo, error) { return nil, errRaced })
	if _, err := canonicalDirPath(t.TempDir()); !errors.Is(err, errRaced) {
		t.Errorf("canonicalDirPath() error = %v, want the stat failure", err)
	}
}
