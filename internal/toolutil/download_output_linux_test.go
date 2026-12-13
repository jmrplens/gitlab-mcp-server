// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build linux

// download_output_linux_test.go races WriteDownloadOutputFile against a
// directory on its destination's path exchanged for a link out of the allowed
// roots and back, as fast as the kernel allows, which only Linux's
// renameat2(RENAME_EXCHANGE) can do atomically.
package toolutil

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// exchangeRaceCalls and exchangeRaceTime bound each race: it stops at
// whichever comes first, the number of downloads or the time. Before the
// destination's directory was held, a download landed outside the roots
// within a few calls.
const (
	exchangeRaceCalls = 3000
	exchangeRaceTime  = 3 * time.Second
)

// TestWriteDownloadOutputFile_ADirectoryExchangedInALoop_NeverWritesOutside
// verifies that no download lands outside the allowed roots while another
// thread keeps exchanging a directory on its destination's path with a link
// to a directory of the same shape outside them, which hits every window
// between the check and the rename the deterministic swap tests stage one at
// a time. Many downloads are refused and some succeed; the property is only
// that none of them, and none of their temporary files, is left where the
// link leads.
func TestWriteDownloadOutputFile_ADirectoryExchangedInALoop_NeverWritesOutside(t *testing.T) {
	for _, level := range swapLevels[:2] {
		t.Run(level.name, func(t *testing.T) {
			f := newSwapFixture(t)
			exchange := exchangeForALink(t, f, level.depth)
			race := raceDownloads(f, exchange)
			if race.exchangeErr != nil {
				t.Fatalf("renameat2(RENAME_EXCHANGE) error = %v after %d exchanges", race.exchangeErr, race.exchanges)
			}
			if race.exchanges == 0 {
				t.Fatalf("no exchange happened during %d downloads, so the race was never run", race.landed+race.refused)
			}
			t.Logf("%d downloads against %d exchanges: %d put in place, %d refused",
				race.landed+race.refused, race.exchanges, race.landed, race.refused)
			f.assertNothingOutside(t)
		})
	}
}

// exchangeForALink puts a link to the counterpart outside the roots of the
// directory depth levels above the destination's own beside that directory,
// and returns the call that exchanges the two names, once it has seen the
// file system make the exchange there and back. A file system that cannot
// skips the test.
func exchangeForALink(t *testing.T, f swapFixture, depth int) func() error {
	t.Helper()
	swapped, target := filepath.Dir(f.destination), filepath.Join(f.elsewhere, "dir", "inner")
	for range depth {
		swapped, target = filepath.Dir(swapped), filepath.Dir(target)
	}
	link := swapped + "-link"
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	exchange := func() error {
		return unix.Renameat2(unix.AT_FDCWD, swapped, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE)
	}
	if err := exchange(); errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EOPNOTSUPP) {
		t.Skipf("this file system cannot exchange two names: %v", err)
	} else if err != nil {
		t.Fatalf("renameat2(RENAME_EXCHANGE) error = %v", err)
	}
	if err := exchange(); err != nil {
		t.Fatalf("renameat2(RENAME_EXCHANGE) back error = %v", err)
	}
	return exchange
}

// exchangeRace is what a race of downloads against exchanges came to.
type exchangeRace struct {
	landed, refused int
	exchanges       int64
	exchangeErr     error
}

// raceDownloads downloads to f's destination while another goroutine calls
// exchange in a loop, until the budget is spent or a download is found where
// the link leads, and reports what happened. The goroutine asserts nothing:
// its error is returned once it has stopped.
func raceDownloads(f swapFixture, exchange func() error) exchangeRace {
	var (
		race      exchangeRace
		stop      atomic.Bool
		exchanges atomic.Int64
		wg        sync.WaitGroup
	)
	wg.Go(func() {
		for !stop.Load() {
			if err := exchange(); err != nil {
				race.exchangeErr = err
				return
			}
			exchanges.Add(1)
		}
	})
	outside := filepath.Join(f.elsewhere, "dir", "inner", filepath.Base(f.destination))
	deadline := time.Now().Add(exchangeRaceTime)
	for race.landed+race.refused < exchangeRaceCalls && time.Now().Before(deadline) {
		if _, err := WriteDownloadOutputFile(f.destination, writeChunks([]string{"the download"})); err != nil {
			race.refused++
		} else {
			race.landed++
		}
		if _, err := os.Lstat(outside); err == nil {
			break
		}
	}
	stop.Store(true)
	wg.Wait()
	race.exchanges = exchanges.Load()
	return race
}
