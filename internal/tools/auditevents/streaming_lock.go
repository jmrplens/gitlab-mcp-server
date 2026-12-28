// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// streaming_lock.go keeps two updates of one streaming destination from
// undoing each other. GitLab replaces a destination's settings and headers
// whole with what an update sends, and has no version to compare, no
// condition an update can carry and no mutation of one header
// (Mutations::AuditEvents::Group::AuditEventStreamingDestinations::Update and
// the one of the instance, at v19.7.0-ee), so an update is a read followed by
// a write and whoever writes last wins. Two of this server take turns. One
// made elsewhere, in GitLab's own page, by another client or by another copy
// of this server, is kept as long as it was made before the second read, and
// is lost if it lands between that read and the write.

package auditevents

import (
	"context"
	"fmt"
	"reflect"
	"sync"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
)

// streamLocks are the destinations being updated, each held by one caller at a
// time. One nobody holds or waits for has no entry.
type streamLocks struct {
	mu   sync.Mutex
	held map[string]*streamLock
}

// streamLock is the turn of one destination, taken by filling turn, and how
// many callers hold it or wait for it.
type streamLock struct {
	turn  chan struct{}
	users int
}

// updatingStreams are the destinations this process is updating. They are
// shared by every credential, since two of them may change one destination.
// Only a caller GitLab answered the destination to comes this far.
var updatingStreams streamLocks

// streamLockKey names a destination across the instances one process serves.
func streamLockKey(client *gitlabclient.Client, gid string) string {
	return client.GL().BaseURL().String() + " " + gid
}

// acquire waits for the turn of key and returns what gives it back, or the
// context's error when the call ends first.
func (l *streamLocks) acquire(ctx context.Context, key string) (release func(), err error) {
	l.mu.Lock()
	if l.held == nil {
		l.held = map[string]*streamLock{}
	}
	lock := l.held[key]
	if lock == nil {
		lock = &streamLock{turn: make(chan struct{}, 1)}
		l.held[key] = lock
	}
	lock.users++
	l.mu.Unlock()

	select {
	case lock.turn <- struct{}{}:
		return func() {
			<-lock.turn
			l.leave(key, lock)
		}, nil
	case <-ctx.Done():
		l.leave(key, lock)
		return nil, ctx.Err()
	}
}

// leave forgets key once nobody holds it or waits for it.
func (l *streamLocks) leave(key string, lock *streamLock) {
	l.mu.Lock()
	defer l.mu.Unlock()
	lock.users--
	if lock.users == 0 {
		delete(l.held, key)
	}
}

// streamUpdate is one update of a destination, and what the question of its
// guard names.
type streamUpdate struct {
	op     string
	gid    string
	target i18n.Message
	fields StreamUpdateFields
}

// prepare reads the destination with read, asks about what the update changes
// of it and returns what to send, and release, which the caller calls once
// GitLab answered. An update of the settings or the headers takes the turn of
// the destination and reads it again right before the write, and is built on
// that read: the question may have waited for a person, and GitLab would
// replace whatever changed in the meantime. When what the call does is no
// longer what was asked about, nothing is to be sent.
func (u streamUpdate) prepare(ctx context.Context, client *gitlabclient.Client, read func() (storedStream, error)) (vars map[string]any, release func(), err error) {
	vars, asked, err := u.build(read)
	if err != nil {
		return nil, nil, err
	}
	err = confirmStreamChange(ctx, u.op, u.target, u.gid, asked)
	if err != nil {
		return nil, nil, err
	}
	if !u.fields.settings() {
		return vars, func() {
			// No turn was taken, so there is none to give back.
		}, nil
	}
	release, err = updatingStreams.acquire(ctx, streamLockKey(client, u.gid))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: the call ended while another update of the destination was being made, so nothing was written: %w", u.op, err)
	}
	vars, changes, err := u.build(read)
	if err == nil && !reflect.DeepEqual(asked, changes) {
		err = fmt.Errorf("%s: the destination changed after it was read, so this update would do something else than what was asked about, and nothing was written: read it with the list of the same scope and send the update again if it is still wanted", u.op)
	}
	if err != nil {
		release()
		return nil, nil, err
	}
	return vars, release, nil
}

// build reads the destination and returns what the update sends for it, and
// what about it a person has to agree to.
func (u streamUpdate) build(read func() (storedStream, error)) (vars map[string]any, changes []i18n.Message, err error) {
	stored, err := read()
	if err != nil {
		return nil, nil, err
	}
	return u.fields.variables(u.op, u.gid, stored)
}
