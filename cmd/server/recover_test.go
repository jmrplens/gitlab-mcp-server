// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestRecoverPanics_KeepsTheProcessAndHidesTheStack pins the backstop that
// stops one request's defect from ending everyone else's session.
//
// The SDK runs each request on its own goroutine and does not recover, so
// before this middleware a nil dereference in any handler killed the binary.
// On the hosted endpoint that meant every tenant sharing the process, not just
// the caller who triggered it.
//
// Two things are asserted: the caller gets a well-formed internal error rather
// than a dropped connection, and the panic's text does not travel in it. A
// panic message can carry a path, a token fragment or part of a query, and the
// client that tripped the bug is not owed any of it; the stack goes to the log
// instead, where the defect can be found and fixed.
func TestRecoverPanics_KeepsTheProcessAndHidesTheStack(t *testing.T) {
	const secret = "glpat-secret-in-the-panic-message"

	tests := []struct {
		name    string
		handler mcp.MethodHandler
		wantErr bool
	}{
		{
			name: "a panicking handler becomes an internal error",
			handler: func(context.Context, string, mcp.Request) (mcp.Result, error) {
				panic("boom " + secret)
			},
			wantErr: true,
		},
		{
			name: "a runtime error is recovered like any other panic",
			handler: func(context.Context, string, mcp.Request) (mcp.Result, error) {
				// What crashed the server was a runtime error, a nil
				// *ClientCapabilities read as though it were present. The
				// runtime error raised here is a bounds check instead, which
				// recovers the same way and is raised by the runtime itself
				// rather than by the processor: on Windows a nil dereference
				// is a hardware exception, and on a host whose processor
				// saves AMX state its context overruns the stack the runtime
				// reserves for it and kills the test binary (issue 467,
				// https://github.com/golang/go/issues/81238).
				_ = elementAt(nil, 0)
				return &mcp.CallToolResult{}, nil
			},
			wantErr: true,
		},
		{
			name: "a handler that returns normally is untouched",
			handler: func(context.Context, string, mcp.Request) (mcp.Result, error) {
				return &mcp.CallToolResult{}, nil
			},
			wantErr: false,
		},
		{
			name: "a handler's own error is passed through unchanged",
			handler: func(context.Context, string, mcp.Request) (mcp.Result, error) {
				return nil, errors.New("the handler's own failure")
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := recoverPanics(tt.handler)(context.Background(), "tools/call", nil)

			if !tt.wantErr {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				if result == nil {
					t.Error("the result was dropped for a handler that returned one")
				}
				return
			}
			if err == nil {
				t.Fatal("expected an error")
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("the panic message reached the caller: %v", err)
			}
		})
	}

	t.Run("the recovered error carries the internal-error code", func(t *testing.T) {
		_, err := recoverPanics(func(context.Context, string, mcp.Request) (mcp.Result, error) {
			panic("boom")
		})(context.Background(), "tools/call", nil)

		var rpcErr *jsonrpc.Error
		if !errors.As(err, &rpcErr) {
			t.Fatalf("error does not carry a JSON-RPC code: %v", err)
		}
		if rpcErr.Code != jsonrpc.CodeInternalError {
			t.Errorf("code = %d, want %d (internal error)", rpcErr.Code, jsonrpc.CodeInternalError)
		}
	})
}

// TestRecoverPanics_LogsTheDefectAtError pins where the panic goes instead of
// the caller: an ERROR record naming the method and carrying the panic's text.
// A recovered panic is a defect that is now invisible to the client by design,
// so the log line is the only trace of it, and a deployment logging at warn
// must still see it.
//
// Not parallel: it replaces the process-wide default logger.
func TestRecoverPanics_LogsTheDefectAtError(t *testing.T) {
	var logged bytes.Buffer
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelWarn})))

	_, _ = recoverPanics(func(context.Context, string, mcp.Request) (mcp.Result, error) {
		panic("boom in the handler")
	})(context.Background(), "resources/read", nil)

	for _, want := range []string{`"level":"ERROR"`, `"method":"resources/read"`, "boom in the handler"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(logged.String(), want) {
				t.Errorf("the recovered panic's log line does not carry %s: %q", want, logged.String())
			}
		})
	}
}

// elementAt returns s[i]. It is kept out of line so that the compiler cannot
// prove the index out of range above and refuse it at compile time; the
// bounds check runs, and panics with a runtime error, when the call does.
//
//go:noinline
func elementAt(s []int, i int) int { return s[i] }
