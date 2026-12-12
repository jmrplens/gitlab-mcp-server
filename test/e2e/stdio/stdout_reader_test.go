// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

// stdout_reader_test.go gives each session one reader of the server's stdout.
//
// A bufio.Reader is not safe for concurrent use, and the harness used to start
// a goroutine per read that called ReadString on the session's reader and was
// abandoned when the read timed out. t.Fatalf ends only the test function it
// is called in, so when the timed-out read was in a subtest, the parent test or
// the next subtest went on with the same session and started another read
// while the first was still blocked. Two readers on one buffer each add what
// they read to its write index, and on macOS that ended the package with
// "slice bounds out of range [:4547] with capacity 4096" (issue 2022).
//
// Now one goroutine, started with the process, reads the pipe until it closes
// and hands each line on through a channel. Every read receives from that
// channel, so a read that gives up leaves nothing behind, and the line it was
// waiting for goes to the next read instead of to a goroutine nobody listens
// to.
package stdioe2e

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// stdoutLineBuffer is how many lines the reader holds for a test that has not
// read them yet. The pipe itself used to be the only buffer, so this adds room
// rather than taking any away: a server writes on as long as either has some.
const stdoutLineBuffer = 64

// stdoutCloseWithin bounds the wait for stdout to close after the process has
// exited. The pipe closes when the process does, so this is a backstop for a
// pipe something else still holds open, not a duration any case waits out.
const stdoutCloseWithin = 5 * time.Second

var (
	// errReadTimedOut reports that nothing reached stdout within the window a
	// read was given.
	errReadTimedOut = errors.New("nothing reached stdout")
	// errStdoutClosed reports that the server closed stdout, so nothing more
	// will reach it.
	errStdoutClosed = errors.New("the server closed stdout")
	// errNotJSON reports a stdout line that does not decode as a JSON object.
	errNotJSON = errors.New("stdout carried a line that is not JSON")
)

// readStdout is the one reader of the server's stdout. It hands on every line,
// and a final fragment with no newline, until the pipe closes, then records
// why the read ended and closes stdoutLines.
//
// The fragment is handed on because the refusal cases ask whether any byte at
// all reached stdout, not whether a whole line did. Nothing here touches a
// *testing.T: what the server wrote is judged on the test goroutine.
func (s *session) readStdout(stdout io.Reader) {
	defer close(s.stdoutLines)
	reader := bufio.NewReader(stdout)
	for {
		line, err := reader.ReadString('\n')
		if line != "" {
			select {
			case s.stdoutLines <- line:
			case <-s.stopReading:
			}
		}
		if err != nil {
			s.stdoutErr = err
			return
		}
	}
}

// nextLine returns the next thing the server wrote to stdout, waiting at most
// within for it. It fails with errReadTimedOut when nothing arrived in time and
// with errStdoutClosed once the pipe has closed and every line before that has
// been read.
//
// A read that times out takes nothing: the line it was waiting for stays in
// the channel for the next read.
func (s *session) nextLine(within time.Duration) (string, error) {
	timer := time.NewTimer(within)
	defer timer.Stop()
	select {
	case line, open := <-s.stdoutLines:
		if !open {
			return "", fmt.Errorf("%w: %w", errStdoutClosed, s.stdoutErr)
		}
		return line, nil
	case <-timer.C:
		return "", fmt.Errorf("%w within %s", errReadTimedOut, within)
	}
}

// tryReadRawMessage is readRawMessage reporting what went wrong rather than
// failing the test, for a case whose subject is a read that comes back empty.
// A line that does not decode is returned beside errNotJSON, so the caller can
// show it.
func (s *session) tryReadRawMessage(within time.Duration) (string, map[string]any, error) {
	line, err := s.nextLine(within)
	if err != nil {
		return "", nil, err
	}
	var decoded map[string]any
	if unmarshalErr := json.Unmarshal([]byte(line), &decoded); unmarshalErr != nil {
		return line, nil, fmt.Errorf("%w: %w", errNotJSON, unmarshalErr)
	}
	return line, decoded, nil
}

// stdoutUntilClosed returns everything on stdout that no read has taken, once
// the server has closed it, for a case asking whether a process that refused to
// start wrote anything there. It fails the test when stdout is still open
// after within, since whether the server wrote to it then cannot be told.
func (s *session) stdoutUntilClosed(t *testing.T, within time.Duration) string {
	t.Helper()
	var written strings.Builder
	deadline := time.Now().Add(within)
	for {
		line, err := s.nextLine(time.Until(deadline))
		switch {
		case err == nil:
			written.WriteString(line)
		case errors.Is(err, errStdoutClosed):
			return written.String()
		default:
			t.Fatalf("stdout was still open %s after the process exited, so whether it carried anything cannot be told (so far: %q)\nstderr: %s",
				within, written.String(), s.stderrText())
		}
	}
}

// readTimeoutWindow is how long the read that is meant to time out waits. The
// response it waits for is held by the instance until the test releases it, so
// the window is not a race with the server, only the time the case spends.
const readTimeoutWindow = 500 * time.Millisecond

// TestSession_ReadThatTimedOut_LeavesItsLineToTheNextRead pins what a read
// that timed out leaves behind on a session the test goes on using.
//
// The instance holds the version the server's startup asks first, so a
// tools/list sent after the handshake is held until the catalog is ready and
// cannot be answered while the read waiting for it times out. A ping sent next
// is answered at once, and call must receive that answer: under the harness
// this replaced, the timed-out read's goroutine was still blocked on the same
// buffer and took the ping's answer, or raced the next read for it, which the
// race workflow reports. Once the instance answers, the listing's response
// reaches the read after that, so the line the timed-out read was waiting for
// went to the next read that asked, not to the read that gave up.
func TestSession_ReadThatTimedOut_LeavesItsLineToTheNextRead(t *testing.T) {
	fake := startFakeGitLab(t)
	fake.versionHold = make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(fake.versionHold) }) }
	t.Cleanup(release)
	s := startSession(t, baseEnv(fake.URL))

	s.call(t, legacyInitialize(1))
	s.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	s.send(t, legacyRequest(2, "tools/list", ""))

	// Notifications may come first; the read this case is about is the one
	// that finds nothing.
	deadline := time.Now().Add(callTimeout)
	for {
		line, got, err := s.tryReadRawMessage(readTimeoutWindow)
		if errors.Is(err, errReadTimedOut) {
			break
		}
		if err != nil {
			t.Fatalf("the read meant to time out failed otherwise: %v (line %q)\nstderr: %s", err, line, s.stderrText())
		}
		if _, isNotification := got["method"]; !isNotification || got["id"] != nil {
			t.Fatalf("the held listing was answered before any read timed out, so the case proves nothing: %s", line)
		}
		if time.Now().After(deadline) {
			t.Fatalf("notifications kept arriving for %s, so no read timed out\nstderr: %s", callTimeout, s.stderrText())
		}
	}

	pong := s.call(t, `{"jsonrpc":"2.0","id":3,"method":"ping"}`)
	if pong["error"] != nil {
		t.Fatalf("the ping after the timed-out read was refused: %v", pong)
	}

	release()
	var listed map[string]any
	for {
		line, got := s.readRawMessage(t, registrationTimeout)
		if _, isNotification := got["method"]; isNotification && got["id"] == nil {
			continue
		}
		if !sameID(got["id"], 2) {
			t.Fatalf("the next response answers id %v, want the listing's 2, which the timed-out read was waiting for: %s", got["id"], line)
		}
		listed = got
		break
	}
	if names := toolNames(t, listed); len(names) == 0 {
		t.Errorf("the listing the timed-out read was waiting for lists no tools: %v", listed)
	}
}
