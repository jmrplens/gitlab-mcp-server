// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// TestDo_TransientAnswers_AreRetriedTwoSecondsApart holds the client to
// retrying a transport error and a transient status as many times as asked,
// and to answering anything else at once.
func TestDo_TransientAnswers_AreRetriedTwoSecondsApart(t *testing.T) {
	cases := []struct {
		name       string
		statuses   []int
		retries    int
		wantStatus int
		wantAsks   int32
	}{
		{name: "success", statuses: []int{200}, retries: 3, wantStatus: 200, wantAsks: 1},
		{name: "client error is final", statuses: []int{404}, retries: 3, wantStatus: 404, wantAsks: 1},
		{name: "transient then success", statuses: []int{502, 429, 201}, retries: 3, wantStatus: 201, wantAsks: 3},
		{name: "transient to the end", statuses: []int{503, 503, 503, 503, 503}, retries: 3, wantStatus: 503, wantAsks: 4},
		{name: "no retries", statuses: []int{500, 200}, wantStatus: 500, wantAsks: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var asks atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				n := int(asks.Add(1)) - 1
				w.WriteHeader(tc.statuses[min(n, len(tc.statuses)-1)])
			}))
			defer server.Close()
			to := newTestOrchestrator(t, nil)
			answer, err := to.do(context.Background(), apiRequest{url: server.URL, retries: tc.retries})
			if err != nil || answer.status != tc.wantStatus || asks.Load() != tc.wantAsks {
				t.Fatalf("do = (%d, %v) after %d asks, want (%d, nil) after %d", answer.status, err, asks.Load(), tc.wantStatus, tc.wantAsks)
			}
		})
	}
}

// TestDo_TransportError_IsReturnedAfterTheRetries holds a request nothing
// answers to the error, after the retries it was given.
func TestDo_TransportError_IsReturnedAfterTheRetries(t *testing.T) {
	to := newTestOrchestrator(t, nil)
	to.http = &http.Client{Transport: refusingTransport{}}
	if _, err := to.do(context.Background(), apiRequest{url: "http://gitlab.invalid", retries: 2}); err == nil {
		t.Fatal("do succeeded")
	}
	if len(to.slept) != 2 {
		t.Fatalf("slept %d times, want 2", len(to.slept))
	}
	if got := statusText(apiAnswer{}, errors.New("x")); got != "000" {
		t.Fatalf("statusText of an error = %q", got)
	}
	if got := statusText(apiAnswer{status: 418}, nil); got != "418" {
		t.Fatalf("statusText = %q", got)
	}
}

// scriptedTransport answers each request with the next status of its script,
// where 0 is a connection that fails, and repeats the last one.
type scriptedTransport struct {
	statuses []int
	asked    int
}

// RoundTrip answers the next request of the script.
func (s *scriptedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	status := s.statuses[min(s.asked, len(s.statuses)-1)]
	s.asked++
	if status == 0 {
		return refusingTransport{}.RoundTrip(r)
	}
	return &http.Response{StatusCode: status, Body: http.NoBody, Request: r}, nil
}

// TestDo_TransportErrorAfterAnAnswer_KeepsTheLastAnswer holds a request some
// attempt was answered to that answer, when the attempts after it failed on
// the way or were cut short, since its status says more than their error.
func TestDo_TransportErrorAfterAnAnswer_KeepsTheLastAnswer(t *testing.T) {
	cases := []struct {
		name        string
		statuses    []int
		interrupted bool
		want        int
	}{
		{name: "failed after an answer", statuses: []int{503, 0}, want: 503},
		{name: "answered twice, then failed", statuses: []int{0, 503, 502, 0}, want: 502},
		{name: "wait between attempts cut short", statuses: []int{503}, interrupted: true, want: 503},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			to := newTestOrchestrator(t, nil)
			to.http = &http.Client{Transport: &scriptedTransport{statuses: tc.statuses}}
			if tc.interrupted {
				to.sleep = func(context.Context, time.Duration) error { return context.Canceled }
			}
			answer, err := to.do(context.Background(), apiRequest{url: "http://gitlab.invalid", retries: 3})
			if err != nil || answer.status != tc.want {
				t.Fatalf("do = (%d, %v), want (%d, nil)", answer.status, err, tc.want)
			}
		})
	}
}

// TestDoOnce_Request_CarriesItsHeadersBodyAndCredential holds one request to
// the method, headers, body, content type and basic credential it was given,
// and to a redirect answered rather than followed.
func TestDoOnce_Request_CarriesItsHeadersBodyAndCredential(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, _ := r.BasicAuth()
		if r.Method != http.MethodPut || r.Header.Get("Private-Token") != "t" || r.Header.Get("Content-Type") != formContentType ||
			user != "admin" || password != "pw" {
			t.Errorf("request = %s %v", r.Method, r.Header)
		}
		_ = r.ParseForm()
		if r.PostForm.Get("a b") != "c&d" {
			t.Errorf("form = %v", r.PostForm)
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer server.Close()
	to := newTestOrchestrator(t, nil)
	to.http = newHTTPClient()
	answer, err := to.doOnce(context.Background(), apiRequest{
		method: http.MethodPut, url: server.URL, header: privateToken("t"),
		body: form("a b", "c&d"), contentType: formContentType, basicUser: "admin", basicPassword: "pw",
	})
	if err != nil || answer.status != http.StatusFound {
		t.Fatalf("doOnce = (%d, %v), want the redirect answered", answer.status, err)
	}
	if _, badErr := to.doOnce(context.Background(), apiRequest{url: "://bad"}); badErr == nil {
		t.Fatal("doOnce of a malformed URL succeeded")
	}
}

// TestJSONFields_Bodies_GiveTheFieldAsText holds the two readers to a field's
// text, a number written as it is, and nothing for null, a missing field or
// a body of another shape.
func TestJSONFields_Bodies_GiveTheFieldAsText(t *testing.T) {
	cases := []struct {
		name, body, want string
		first            bool
	}{
		{name: "string", body: `{"token":"glpat"}`, want: "glpat"},
		{name: "number", body: `{"token":7}`, want: "7"},
		{name: "null", body: `{"token":null}`, want: ""},
		{name: "missing", body: `{}`, want: ""},
		{name: "array to object reader", body: `[{"token":"x"}]`, want: ""},
		{name: "first element", body: `[{"token":"x"},{"token":"y"}]`, want: "x", first: true},
		{name: "empty array", body: `[]`, want: "", first: true},
		{name: "object to array reader", body: `{"token":"x"}`, want: "", first: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			read := jsonField
			if tc.first {
				read = jsonFirstField
			}
			if got := read([]byte(tc.body), "token"); got != tc.want {
				t.Fatalf("read = %q, want %q", got, tc.want)
			}
		})
	}
	if clip([]byte("abcdef"), 3) != "abc" || clip([]byte("ab"), 3) != "ab" {
		t.Fatal("clip")
	}
	if got := bearer("t").Get("Authorization"); got != "Bearer t" {
		t.Fatalf("bearer = %q", got)
	}
}
