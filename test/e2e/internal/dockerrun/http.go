// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// http.go is how the orchestrator asks GitLab and Bitbucket, and how it reads
// what they answer. It took over from curl and the python3 snippets that read
// curl's output: one request shape with curl's bounds (a connect timeout, a
// whole-request deadline and three retries two seconds apart), and two JSON
// reads that answer the empty string for anything they cannot read, as the
// snippets printed one.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// apiRequest is one HTTP request.
type apiRequest struct {
	method string
	url    string
	// header holds the request's headers, the credential among them.
	header http.Header
	// body is sent as it is, with contentType; nil sends none.
	body        []byte
	contentType string
	// timeout bounds each attempt, connection and answer together, as
	// curl's --max-time does; zero leaves it to the context.
	timeout time.Duration
	// retries is how many more attempts a transient failure earns, two
	// seconds apart, as curl's --retry 3 --retry-delay 2.
	retries int
	// basicUser and basicPassword authenticate the request when basicUser is
	// set.
	basicUser, basicPassword string
}

// apiAnswer is what one request was answered with.
type apiAnswer struct {
	status int
	body   []byte
}

// connectTimeout bounds the connection of every request, as curl's
// --connect-timeout 5 did.
const connectTimeout = 5 * time.Second

// newHTTPClient returns the client the orchestrator asks with. It follows no
// redirect, as curl without -L did not, so a request answered with one
// reports that status rather than whatever the redirect leads to.
func newHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: connectTimeout}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// transientStatus reports the HTTP statuses curl's --retry treats as
// transient: a request answered with one of them is asked again.
func transientStatus(status int) bool {
	switch status {
	case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

// do sends one request, asking again after a transport failure or a
// transient status while it has retries left, and returns the last answer.
// The error is set only when no attempt was answered at all; an answer of any
// status is the caller's to judge.
func (o *orchestrator) do(ctx context.Context, r apiRequest) (apiAnswer, error) {
	var lastErr error
	for attempt := 0; ; attempt++ {
		answer, err := o.doOnce(ctx, r)
		switch {
		case err == nil && !transientStatus(answer.status):
			return answer, nil
		case attempt >= r.retries || ctx.Err() != nil:
			if err != nil {
				return apiAnswer{}, err
			}
			return answer, nil
		}
		lastErr = err
		if sleepErr := o.sleep(ctx, 2*time.Second); sleepErr != nil {
			if lastErr != nil {
				return apiAnswer{}, lastErr
			}
			return answer, nil
		}
	}
}

// doOnce sends one attempt of a request.
func (o *orchestrator) doOnce(ctx context.Context, r apiRequest) (apiAnswer, error) {
	if r.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.timeout)
		defer cancel()
	}
	var body io.Reader
	if r.body != nil {
		body = bytes.NewReader(r.body)
	}
	method := r.method
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, r.url, body)
	if err != nil {
		return apiAnswer{}, err
	}
	maps.Copy(req.Header, r.header)
	if r.contentType != "" {
		req.Header.Set("Content-Type", r.contentType)
	}
	if r.basicUser != "" {
		req.SetBasicAuth(r.basicUser, r.basicPassword)
	}
	resp, err := o.http.Do(req)
	if err != nil {
		return apiAnswer{}, err
	}
	defer resp.Body.Close()
	content, err := io.ReadAll(resp.Body)
	if err != nil {
		return apiAnswer{}, err
	}
	return apiAnswer{status: resp.StatusCode, body: content}, nil
}

// form encodes a form body, the pairs in the order given, which is the order
// curl's -d arguments sent them in. A key may repeat, as scopes[] does.
func form(pairs ...string) []byte {
	var b strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		if b.Len() > 0 {
			b.WriteByte('&')
		}
		b.WriteString(url.QueryEscape(pairs[i]))
		b.WriteByte('=')
		b.WriteString(url.QueryEscape(pairs[i+1]))
	}
	return []byte(b.String())
}

// formContentType is the content type a form body is sent with.
const formContentType = "application/x-www-form-urlencoded"

// bearer and privateToken are the two ways a request names its credential.
func bearer(token string) http.Header {
	return http.Header{"Authorization": {"Bearer " + token}}
}

func privateToken(token string) http.Header {
	return http.Header{"Private-Token": {token}}
}

// jsonField returns one field of a JSON object as text, and the empty string
// when the body is not a JSON object, the field is missing or it is null. A
// number is written as JSON wrote it, so an id reads back as the digits
// GitLab sent; a string is written without its quotes.
func jsonField(body []byte, field string) string {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(body, &object); err != nil {
		return ""
	}
	return rawText(object[field])
}

// jsonFirstField returns one field of the first element of a JSON array, and
// the empty string when the body is not an array of objects, is empty, or the
// field is missing or null.
func jsonFirstField(body []byte, field string) string {
	var array []json.RawMessage
	if err := json.Unmarshal(body, &array); err != nil || len(array) == 0 {
		return ""
	}
	return jsonField(array[0], field)
}

// rawText writes a JSON value as text: a string without its quotes, null and
// nothing as the empty string, and anything else as JSON wrote it.
func rawText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}
	var text string
	if err := json.Unmarshal(trimmed, &text); err == nil {
		return text
	}
	return string(trimmed)
}

// clip returns at most n bytes of a body as text, which is how much of an
// answer a warning quotes.
func clip(body []byte, n int) string {
	if len(body) > n {
		body = body[:n]
	}
	return string(body)
}

// statusText writes an answer's status the way the scripts printed curl's
// %{http_code}: the number, or 000 when nothing answered.
func statusText(answer apiAnswer, err error) string {
	if err != nil || answer.status == 0 {
		return "000"
	}
	return strconv.Itoa(answer.status)
}
