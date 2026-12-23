// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package testutil

import (
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// ErrRequestRefused is what every request a client of [NewRefusingClient]
// builds fails with.
var ErrRequestRefused = errors.New("the request was refused while it was built")

// RefusedRequests holds what the client of [NewRefusingClient] was asked to
// build, each request as its method, a space and its escaped path.
type RefusedRequests struct {
	mu    sync.Mutex
	built []string
}

// NewRefusingClient returns a client that builds no request, and the record of
// the ones it was asked for. It is the fixture for the error branch after
// NewRequest, NewRequestToURL or UploadRequest, which no input reaches: a path
// a handler joins from escaped segments always decodes, and an options struct
// of plain fields always encodes.
//
// client-go applies the client's default request options to every request
// before any other option, and stops at the first that fails, so the refusal
// is one of those rather than a seam in the handler. It comes after the method
// and the URL are set, which is what lets the record say what would have been
// asked. The methods of client-go build their requests the same way, so they
// are refused too, which makes this the wrong fixture for a handler that has to
// read something before the request under test. A GraphQL document is recorded
// as POST /api/v4/, the URL client-go builds it on before it points the request
// at the GraphQL endpoint.
//
// The mock behind the client is [ForbiddenHandler], so a request that left
// anyway fails the test at cleanup, and a refused one adds nothing to the
// request inventory.
func NewRefusingClient(t *testing.T) (*gitlabclient.Client, *RefusedRequests) {
	t.Helper()
	client := NewTestClient(t, ForbiddenHandler(t))
	refused := &RefusedRequests{}
	// The option only appends to a slice and has no failure to report. Were it
	// ever not installed, the requests would be sent and ForbiddenHandler
	// would fail the test.
	_ = gl.WithRequestOptions(refused.refuse)(client.GL())
	return client, refused
}

// refuse is the request option of [NewRefusingClient].
func (r *RefusedRequests) refuse(req *retryablehttp.Request) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.built = append(r.built, req.Method+" "+req.URL.EscapedPath())
	return ErrRequestRefused
}

// refusalReporter is the part of a test [RefusedRequests.AssertOnly] reports
// through.
type refusalReporter interface {
	Helper()
	Errorf(format string, args ...any)
}

// AssertOnly reports a call that did not end in the refusal of exactly one
// request, the one with this method and this escaped path: an err that does
// not wrap [ErrRequestRefused] is a handler that swallowed the failure or
// failed before it, a second request one that carried on after it, and another
// method or path one that would have asked GitLab for something else.
func (r *RefusedRequests) AssertOnly(t refusalReporter, err error, method, path string) {
	t.Helper()
	if !errors.Is(err, ErrRequestRefused) {
		t.Errorf("error = %v, want it to wrap %q", err, ErrRequestRefused)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if want := []string{method + " " + path}; !slices.Equal(r.built, want) {
		t.Errorf("requests built = %q, want %q", r.built, want)
	}
}
