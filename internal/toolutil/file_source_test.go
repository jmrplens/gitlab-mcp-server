// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"bytes"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestOpenFileOrBase64Source_Validation pins the mutually-exclusive input
// contract: both sources set and neither source set fail with the op-prefixed
// messages shared by every upload tool.
func TestOpenFileOrBase64Source_Validation(t *testing.T) {
	_, _, _, err := OpenFileOrBase64Source("myOp", "/tmp/x", "aGk=")
	if err == nil || err.Error() != "myOp: provide either file_path or content_base64, not both" {
		t.Errorf("both-set err = %v, want op-prefixed not-both message", err)
	}

	_, _, _, err = OpenFileOrBase64Source("myOp", "", "")
	if err == nil || err.Error() != "myOp: either file_path or content_base64 is required" {
		t.Errorf("neither-set err = %v, want op-prefixed required message", err)
	}
}

// TestOpenFileOrBase64Source_File verifies the streaming file branch: the
// reader yields the file content, size matches, and cleanup closes the file.
func TestOpenFileOrBase64Source_File(t *testing.T) {
	path := filepath.Join(t.TempDir(), "src.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	reader, size, cleanup, err := OpenFileOrBase64Source("myOp", path, "")
	if err != nil {
		t.Fatalf("file branch err = %v, want nil", err)
	}
	defer cleanup()
	if size != 5 {
		t.Errorf("size = %d, want 5", size)
	}
	data, err := io.ReadAll(reader)
	if err != nil || string(data) != "hello" {
		t.Errorf("read = %q (err %v), want hello", data, err)
	}
}

// TestOpenFileOrBase64Source_Base64 verifies the base64 branch: valid content
// decodes with the right size, invalid content fails with the op-prefixed
// base64 message.
func TestOpenFileOrBase64Source_Base64(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("payload"))
	reader, size, cleanup, err := OpenFileOrBase64Source("myOp", "", encoded)
	if err != nil {
		t.Fatalf("base64 branch err = %v, want nil", err)
	}
	defer cleanup()
	if size != int64(len("payload")) {
		t.Errorf("size = %d, want %d", size, len("payload"))
	}
	data, _ := io.ReadAll(reader)
	if string(data) != "payload" {
		t.Errorf("read = %q, want payload", data)
	}

	_, _, _, err = OpenFileOrBase64Source("myOp", "", "!!!not-base64!!!")
	if err == nil || !strings.Contains(err.Error(), "myOp: invalid base64 content") {
		t.Errorf("invalid base64 err = %v, want op-prefixed base64 message", err)
	}
}

// TestReadFileOrBase64 covers the in-memory variant: validation errors,
// file read, missing file, and base64 decode.
func TestReadFileOrBase64(t *testing.T) {
	if _, err := ReadFileOrBase64("op", "", ""); err == nil {
		t.Error("neither-set err = nil, want required message")
	}

	path := filepath.Join(t.TempDir(), "src.bin")
	if err := os.WriteFile(path, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := ReadFileOrBase64("op", path, "")
	if err != nil || r.Len() != 3 {
		t.Errorf("file branch = len %v err %v, want len 3 nil", r, err)
	}

	if _, err = ReadFileOrBase64("op", "/nonexistent/file", ""); err == nil || !strings.HasPrefix(err.Error(), "op: ") {
		t.Errorf("missing file err = %v, want op-prefixed error", err)
	}

	r, err = ReadFileOrBase64("op", "", base64.StdEncoding.EncodeToString([]byte("zz")))
	if err != nil || r.Len() != 2 {
		t.Errorf("base64 branch = len %v err %v, want len 2 nil", r, err)
	}
	if _, err = ReadFileOrBase64("op", "", "!!!"); err == nil || !strings.Contains(err.Error(), "invalid base64 content") {
		t.Errorf("invalid base64 err = %v, want base64 message", err)
	}
}

// TestReadFileOrBase64_TruncatedReadReturnsWrappedError verifies that
// ReadFileOrBase64 wraps an io.ReadFull failure (fewer bytes available than
// os.Stat reported) instead of silently returning a short/zero-padded
// buffer, so callers never mistake a truncated read for the real content.
//
// Real short reads of an already-stat'd, already-opened regular file are a
// TOCTOU race in general, but Linux sysfs attribute files give a
// deterministic, non-racy way to trigger the exact same code path: sysfs
// reports a fixed st_size of one page (4096 bytes) for attribute files
// regardless of their actual content length, so os.Stat over-promises the
// size and the subsequent io.ReadFull genuinely hits io.ErrUnexpectedEOF.
// /sys/class/net/lo/mtu (the loopback interface's MTU, present on every
// Linux system with loopback networking) is used as a stable instance of
// this kernel behavior.
func TestReadFileOrBase64_TruncatedReadReturnsWrappedError(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("relies on a Linux sysfs attribute-file size quirk")
	}
	const path = "/sys/class/net/lo/mtu"
	info, statErr := os.Stat(path)
	if statErr != nil {
		t.Skipf("cannot stat %s: %v", path, statErr)
	}
	data, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Skipf("cannot read %s: %v", path, readErr)
	}
	if info.Size() <= int64(len(data)) {
		t.Skipf("%s no longer over-reports its size (stat=%d, actual=%d); sysfs quirk not present", path, info.Size(), len(data))
	}
	// sysfs is nobody's workspace, so the allow-list has to name it before the
	// short-read branch is reachable at all.
	t.Setenv(UploadDirAllowlistEnv, "/sys")

	_, err := ReadFileOrBase64("op", path, "")
	if err == nil {
		t.Fatal("ReadFileOrBase64() error = nil, want wrapped read error for a short read")
	}
	if !strings.Contains(err.Error(), "op: reading file:") {
		t.Errorf("ReadFileOrBase64() error = %q, want it prefixed with %q", err, "op: reading file:")
	}
}

// TestReadFileOrBase64_AReadShorterThanItsStat_ReturnsWrappedError is the
// short read above on every platform (issue 1212). The sysfs quirk exists on
// Linux alone, so on Windows and macOS the read's failure was never reached.
// Here the descriptor the open hands back is positioned at its end, the way a
// file that shrank between the stat and the read leaves it: the stat still
// promises every byte, and the read finds none.
func TestReadFileOrBase64_AReadShorterThanItsStat_ReturnsWrappedError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "upload.txt")
	if err := os.WriteFile(path, []byte("twelve bytes"), 0o600); err != nil {
		t.Fatalf("write the upload: %v", err)
	}
	replaceForTest(t, &openResolved, func(name string) (*os.File, error) {
		f, err := openLeafNoFollow(name)
		if err != nil {
			return nil, err
		}
		if _, err = f.Seek(0, io.SeekEnd); err != nil {
			_ = f.Close()
			return nil, err
		}
		return f, nil
	})

	_, err := ReadFileOrBase64("op", path, "")
	if err == nil || !strings.HasPrefix(err.Error(), "op: reading file:") {
		t.Fatalf("ReadFileOrBase64() error = %v, want the read failure prefixed with %q", err, "op: reading file:")
	}
}

// TestFileOrBase64_Base64SizeLimit verifies the content_base64 branch honors
// the configured MaxFileSize, so inline payloads cannot bypass the limit that
// OpenAndValidateFile enforces on file_path sources.
func TestFileOrBase64_Base64SizeLimit(t *testing.T) {
	original := GetUploadConfig()
	SetUploadConfig(4)
	t.Cleanup(func() { SetUploadConfig(original.MaxFileSize) })

	oversized := base64.StdEncoding.EncodeToString([]byte("12345"))
	if _, _, _, err := OpenFileOrBase64Source("op", "", oversized); err == nil ||
		!strings.Contains(err.Error(), "exceeds maximum allowed size") {
		t.Errorf("OpenFileOrBase64Source oversized err = %v, want size-limit error", err)
	}
	if _, err := ReadFileOrBase64("op", "", oversized); err == nil ||
		!strings.Contains(err.Error(), "exceeds maximum allowed size") {
		t.Errorf("ReadFileOrBase64 oversized err = %v, want size-limit error", err)
	}

	within := base64.StdEncoding.EncodeToString([]byte("1234"))
	if _, _, _, err := OpenFileOrBase64Source("op", "", within); err != nil {
		t.Errorf("OpenFileOrBase64Source within-limit err = %v, want nil", err)
	}

	// Far past the limit, which is the case the cheap pre-decode check exists
	// for: base64.DecodedLen overestimates by up to two bytes, so a payload
	// only just over the limit falls through to the exact check after
	// decoding, and only a clearly oversized one is refused without allocating
	// its decoded form at all.
	t.Run("an oversized payload is refused before it is decoded", func(t *testing.T) {
		huge := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 1024)))
		if _, _, _, err := OpenFileOrBase64Source("op", "", huge); err == nil ||
			!strings.Contains(err.Error(), "would exceed maximum allowed size") {
			t.Errorf("OpenFileOrBase64Source oversized err = %v, want the pre-decode size refusal", err)
		}
	})

	// A payload wrapped at line ends, as base64 tools and MIME write it,
	// decodes to what it would unwrapped, so the pre-decode estimate must not
	// count the line breaks DecodeString skips: "MTIz\r\nNA==\r\n" is four
	// bytes, within the limit, though twelve characters estimate nine.
	t.Run("a wrapped payload within the limit is accepted", func(t *testing.T) {
		decoded, err := DecodeBase64Upload("op", "MTIz\r\nNA==\r\n")
		if err != nil || string(decoded) != "1234" {
			t.Errorf("DecodeBase64Upload(wrapped) = %q, %v, want \"1234\", nil", decoded, err)
		}
	})

	// A payload padded with line breaks passes the estimate on its few
	// characters of base64, and is decoded with the breaks removed, so the
	// decode allocates for those characters rather than for the two megabytes
	// of padding, which DecodeString handed the padded text would size its
	// buffer from (some 1.5 MiB). The test runs alone, its parent not being
	// parallel, so the heap's growth over the call is the call's.
	t.Run("a payload padded with line breaks decodes without allocating for them", func(t *testing.T) {
		padded := strings.Repeat("\n", 1<<20) + "MTIz" + strings.Repeat("\r\n", 1<<19)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		decoded, err := DecodeBase64Upload("op", padded)
		runtime.ReadMemStats(&after)
		if err != nil || string(decoded) != "123" {
			t.Fatalf("DecodeBase64Upload(padded) = %q, %v, want \"123\", nil", decoded, err)
		}
		if grown := after.TotalAlloc - before.TotalAlloc; grown > 256<<10 {
			t.Errorf("DecodeBase64Upload(padded) allocated %d bytes, want well under the padding's size", grown)
		}
	})
}

// TestFileOrBase64_NoLimitConfigured_DecodesWhateverArrives verifies that a
// MaxFileSize of zero means unlimited on the content_base64 branch, as it
// already does on the file_path branch.
//
// Neither of the two checks that enforce the limit — the cheap one against
// base64.DecodedLen before decoding and the exact one after it — may read "no
// limit" as a limit of zero bytes, which would refuse every inline payload a
// deployment that configured no maximum ever sends.
func TestFileOrBase64_NoLimitConfigured_DecodesWhateverArrives(t *testing.T) {
	original := GetUploadConfig()
	SetUploadConfig(0)
	t.Cleanup(func() { SetUploadConfig(original.MaxFileSize) })

	payload := strings.Repeat("payload", 64)
	encoded := base64.StdEncoding.EncodeToString([]byte(payload))

	reader, size, cleanup, err := OpenFileOrBase64Source("op", "", encoded)
	if err != nil {
		t.Fatalf("OpenFileOrBase64Source() error = %v, want nil with no configured limit", err)
	}
	defer cleanup()
	if size != int64(len(payload)) {
		t.Errorf("size = %d, want %d", size, len(payload))
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("io.ReadAll() error = %v, want nil", err)
	}
	if string(data) != payload {
		t.Errorf("read %d bytes, want the whole %d-byte payload", len(data), len(payload))
	}
}

// TestDecodeBase64Upload_DecodesOrRefusesWithTheOp verifies the decoder a
// handler with its own file_path branch calls: it hands back the decoded
// payload, and refuses text that is not base64 with an error prefixed by the
// operation, as every upload input error is.
func TestDecodeBase64Upload_DecodesOrRefusesWithTheOp(t *testing.T) {
	original := GetUploadConfig()
	SetUploadConfig(0)
	t.Cleanup(func() { SetUploadConfig(original.MaxFileSize) })

	payload := strings.Repeat("payload", 64)
	decoded, err := DecodeBase64Upload("op", base64.StdEncoding.EncodeToString([]byte(payload)))
	if err != nil {
		t.Fatalf("DecodeBase64Upload() error = %v, want nil", err)
	}
	if string(decoded) != payload {
		t.Errorf("DecodeBase64Upload() decoded %d bytes, want the whole %d-byte payload", len(decoded), len(payload))
	}
	if _, err = DecodeBase64Upload("op", "not base64!"); err == nil || !strings.HasPrefix(err.Error(), "op: invalid base64 content") {
		t.Errorf("DecodeBase64Upload(invalid) error = %v, want the op-prefixed base64 refusal", err)
	}
}

// TestNewLimitedFileReader_DrawsAtMostOneByteBeyondTheLimit verifies that the
// reader stops pulling from its source as soon as it can prove the source is
// over the limit, whatever buffer the caller handed it.
//
// The byte past the limit is the proof, and it is also the whole budget. A
// source that lies about its size — a procfs entry reports zero and yields
// whatever the kernel has — would otherwise be drained into the caller's
// buffer in full before the refusal, which is the read the limit exists to
// prevent rather than merely to report.
func TestNewLimitedFileReader_DrawsAtMostOneByteBeyondTheLimit(t *testing.T) {
	const maxSize = 8
	const sourceSize = 4096
	source := bytes.NewReader(bytes.Repeat([]byte("x"), sourceSize))
	reader := newLimitedFileReader("op", source, maxSize)

	if n, err := reader.Read(make([]byte, 4)); n != 4 || err != nil {
		t.Fatalf("first Read() = %d, %v; want 4, nil", n, err)
	}
	_, err := reader.Read(make([]byte, sourceSize))
	if err == nil || !strings.Contains(err.Error(), "op: file exceeds maximum allowed size") {
		t.Fatalf("second Read() error = %v, want the op-prefixed size refusal", err)
	}
	if drawn := sourceSize - source.Len(); drawn > maxSize+1 {
		t.Errorf("the reader drew %d bytes from the source, want at most %d: the limit plus the byte that proves it was passed",
			drawn, maxSize+1)
	}
}

// TestOpenFileOrBase64Source_ZeroStatSizeFile_Bounded verifies that the
// streaming branch bounds what it reads by the configured limit rather than by
// the size os.Stat reports. A procfs entry is a regular file whose reported
// size is zero and whose content is not, which is how /proc/self/environ — the
// server's own credentials — streamed past a size cap that only ever looked at
// os.Stat.
func TestOpenFileOrBase64Source_ZeroStatSizeFile_Bounded(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("procfs zero-size regular files exist only on Linux")
	}
	const procDir = "/proc"
	if _, err := os.Stat("/proc/self/environ"); err != nil {
		t.Skipf("procfs unavailable: %v", err)
	}
	t.Setenv(UploadDirAllowlistEnv, procDir)

	const limit = 8
	original := GetUploadConfig()
	SetUploadConfig(limit)
	t.Cleanup(func() { SetUploadConfig(original.MaxFileSize) })

	reader, size, cleanup, err := OpenFileOrBase64Source("op", "/proc/self/environ", "")
	if err != nil {
		// Not a skip. The environment gates above already ran, so an error here
		// is the allow-list or the open path refusing for some new reason, and
		// skipping would report a regression in the containment as a pass.
		t.Fatalf("OpenFileOrBase64Source() error = %v, want the procfs entry opened through the allow-list", err)
	}
	defer cleanup()
	if size != 0 {
		t.Fatalf("procfs entry reported size %d, want 0: the zero-size shape is what this test exists to bound", size)
	}

	read, err := io.ReadAll(reader)
	if err == nil {
		t.Fatalf("io.ReadAll() read %d bytes with no error, want the configured limit to stop it", len(read))
	}
	if !strings.Contains(err.Error(), "exceeds maximum allowed size") {
		t.Errorf("io.ReadAll() error = %q, want the size-limit refusal", err)
	}
	if len(read) > limit {
		t.Errorf("io.ReadAll() read %d bytes, want no more than the configured limit of %d", len(read), limit)
	}
}

// TestNewLimitedFileReader_BoundsWhatItYields verifies the streaming bound on a
// synthetic source, so the limit is proven without procfs and stays proven on
// the platforms and in the sandboxes where procfs is not there to prove it.
//
// The boundary is the whole point: a source of exactly the limit reads to EOF,
// and one byte past it is what the reader refuses, because a source that lies
// about its size is only detectable by reading further than it claimed.
func TestNewLimitedFileReader_BoundsWhatItYields(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		maxSize  int64
		wantRead int
		wantErr  bool
	}{
		{name: "empty source", content: "", maxSize: 8, wantRead: 0},
		{name: "under the limit", content: "abc", maxSize: 8, wantRead: 3},
		{name: "exactly the limit", content: "abcdefgh", maxSize: 8, wantRead: 8},
		{name: "one byte over the limit", content: "abcdefghi", maxSize: 8, wantRead: 8, wantErr: true},
		{name: "far over the limit", content: strings.Repeat("x", 4096), maxSize: 8, wantRead: 8, wantErr: true},
		{name: "no limit configured", content: strings.Repeat("x", 4096), maxSize: 0, wantRead: 4096},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := newLimitedFileReader("op", strings.NewReader(tt.content), tt.maxSize)
			read, err := io.ReadAll(reader)
			if (err != nil) != tt.wantErr {
				t.Fatalf("io.ReadAll() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr && !strings.Contains(err.Error(), "op: file exceeds maximum allowed size") {
				t.Errorf("io.ReadAll() error = %q, want the op-prefixed size refusal", err)
			}
			if len(read) > tt.wantRead {
				t.Errorf("io.ReadAll() yielded %d bytes, want no more than %d", len(read), tt.wantRead)
			}
		})
	}
}

// TestLimitedFileReader_ReadAfterTheRefusal_IsRefusedAgain verifies that a
// caller which reads on after the size refusal, rather than stopping at the
// first error the way io.ReadAll does, is refused again without the source
// being asked for another byte, so no read order gets past the limit.
func TestLimitedFileReader_ReadAfterTheRefusal_IsRefusedAgain(t *testing.T) {
	source := strings.NewReader("abcdefghijkl")
	reader := newLimitedFileReader("op", source, 4)
	buf := make([]byte, 16)

	if _, err := reader.Read(buf); err == nil {
		t.Fatal("first Read() error = nil, want the size refusal for a source past the limit")
	}
	remaining := source.Len()
	n, err := reader.Read(buf)
	if err == nil || !strings.Contains(err.Error(), "op: file exceeds maximum allowed size of 4 bytes") {
		t.Errorf("second Read() error = %v, want the size refusal again", err)
	}
	if n != 0 {
		t.Errorf("second Read() = %d bytes, want none", n)
	}
	if source.Len() != remaining {
		t.Errorf("second Read() drew %d more bytes from the source, want none", remaining-source.Len())
	}
}

// TestOpenFileOrBase64Source_FileThatCannotBeOpened_IsPrefixedWithTheOperation
// verifies that a file_path the containment or the filesystem refuses fails
// with the operation in front, the shape every upload input error takes, and
// hands back no reader and no cleanup to call.
func TestOpenFileOrBase64Source_FileThatCannotBeOpened_IsPrefixedWithTheOperation(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent.txt")

	reader, size, cleanup, err := OpenFileOrBase64Source("myOp", missing, "")
	if err == nil || !strings.HasPrefix(err.Error(), "myOp: resolve file path ") {
		t.Fatalf("OpenFileOrBase64Source() error = %v, want the op-prefixed resolution refusal", err)
	}
	if reader != nil || size != 0 || cleanup != nil {
		t.Errorf("OpenFileOrBase64Source() = (%v, %d, cleanup set %t), want nothing beside the error", reader, size, cleanup != nil)
	}
}
