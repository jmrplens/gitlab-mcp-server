// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build windows

// socket_mode_windows.go is the Windows half of unix socket binding.
//
// Windows supports AF_UNIX sockets but not the POSIX permission bits the mode
// describes: access follows the ACL the socket inherits from its directory,
// and there is no umask and no fchmod to apply. Saying so out loud is the
// honest behavior: quietly accepting the flag would let an operator believe
// a restriction is in force that the platform never applied.

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
)

// bindUnixSocket listens on path, warning that the requested mode cannot be
// enforced on this platform.
func bindUnixSocket(ctx context.Context, path string, mode os.FileMode) (net.Listener, error) {
	slog.WarnContext(ctx, "unix socket permission mode is not enforceable on Windows; access follows the directory ACL",
		"requested_mode", mode.Perm().String())

	listener, err := (&net.ListenConfig{}).Listen(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("listening on the unix socket --http-addr names: %w", config.CauseOf(err))
	}
	return listener, nil
}
