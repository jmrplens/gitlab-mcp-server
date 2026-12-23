// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	retryablehttp "github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// sentRequest is one request client-go sent, as the stand-in GitLab read it.
type sentRequest struct {
	method string
	query  url.Values
	body   string
	form   *multipart.Form
}

// unmodeledClient returns a client-go client whose stand-in GitLab answers
// each request with the next of answers, the last one again once they run
// out, and records what every request carried.
func unmodeledClient(t *testing.T, answers ...int) (client *gl.Client, sent *[]sentRequest) {
	t.Helper()
	sent = &[]sentRequest{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := sentRequest{method: r.Method, query: r.URL.Query()}
		if mediaType, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType == "multipart/form-data" {
			form, err := multipart.NewReader(r.Body, params["boundary"]).ReadForm(1 << 20)
			if err != nil {
				t.Errorf("the form does not parse: %v", err)
			}
			got.form = form
		} else if raw, err := io.ReadAll(r.Body); err != nil {
			t.Errorf("read the body: %v", err)
		} else {
			got.body = string(raw)
		}
		status := answers[min(len(*sent), len(answers)-1)]
		*sent = append(*sent, got)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(server.Close)
	client, err := gl.NewClient("token", gl.WithBaseURL(server.URL), gl.WithCustomRetryWaitMinMax(1, 1))
	if err != nil {
		t.Fatalf("NewClient() error: %v", err)
	}
	return client, sent
}

// only returns the one request the stand-in GitLab was sent.
func only(t *testing.T, sent *[]sentRequest) sentRequest {
	t.Helper()
	if len(*sent) != 1 {
		t.Fatalf("GitLab was sent %d requests, want 1", len(*sent))
	}
	return (*sent)[0]
}

// TestSendUnmodeledParams_AWrite_AddsThemToTheJSONBody holds the option to
// the body client-go encoded for a write: every param joins what the option
// struct carries, a nested key lands inside the object it names, and nothing
// else moves.
func TestSendUnmodeledParams_AWrite_AddsThemToTheJSONBody(t *testing.T) {
	client, sent := unmodeledClient(t, http.StatusOK)

	_, _, err := client.SystemHooks.AddHook(&gl.AddHookOptions{URL: new("https://example.com")},
		SendUnmodeledParams(UnmodeledParams{
			"log_failed_deliveries": new(false),
			"custom_headers":        []map[string]string{{"key": "X-Team", "value": "ops"}},
			"position[width]":       7,
		}))
	if err != nil {
		t.Fatalf("AddHook() error: %v", err)
	}
	want := `{"custom_headers":[{"key":"X-Team","value":"ops"}],"log_failed_deliveries":false,` +
		`"position":{"width":7},"url":"https://example.com"}`
	if got := only(t, sent).body; got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

// TestSendUnmodeledParams_EachEntry_WritesInTheListClientGoWrote holds a param
// client-go's list type lacks to landing in each entry of the list client-go
// encoded, one value left out among them, and a call that gives no list, whose
// [EachEntry] is empty, to the body client-go built.
func TestSendUnmodeledParams_EachEntry_WritesInTheListClientGoWrote(t *testing.T) {
	entity := func(path string) gl.BulkImportStartMigrationEntity {
		return gl.BulkImportStartMigrationEntity{SourceFullPath: new(path)}
	}
	for _, tt := range []struct {
		name     string
		entities []gl.BulkImportStartMigrationEntity
		names    []string
		want     string
	}{
		{"a list", []gl.BulkImportStartMigrationEntity{entity("a"), entity("b")}, []string{"", "team"}, `{"entities":[{"source_full_path":"a"},{"destination_name":"team","source_full_path":"b"}]}`},
		{"no list", nil, nil, `{}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client, sent := unmodeledClient(t, http.StatusOK)
			names := make(EachEntry, len(tt.names))
			for i, name := range tt.names {
				names[i] = name
			}
			if _, _, err := client.BulkImports.StartMigration(&gl.BulkImportStartMigrationOptions{Entities: tt.entities},
				SendUnmodeledParams(UnmodeledParams{"entities[destination_name]": names})); err != nil {
				t.Fatalf("StartMigration() error: %v", err)
			}
			if got := only(t, sent).body; got != tt.want {
				t.Errorf("body = %s, want %s", got, tt.want)
			}
		})
	}
}

// TestSendUnmodeledParams_NilOptions_ReplacesTheNullBody holds a write whose
// options are nil, which client-go encodes as the JSON literal null, to a
// body holding the params alone.
func TestSendUnmodeledParams_NilOptions_ReplacesTheNullBody(t *testing.T) {
	client, sent := unmodeledClient(t, http.StatusOK)

	if _, _, err := client.SystemHooks.AddHook(nil, SendUnmodeledParams(UnmodeledParams{"name": "x"})); err != nil {
		t.Fatalf("AddHook() error: %v", err)
	}
	if got := only(t, sent).body; got != `{"name":"x"}` {
		t.Errorf("body = %s, want the param alone", got)
	}
}

// TestSendUnmodeledParams_EachVerbWithABody_AddsThemToTheBody holds each verb
// client-go writes a JSON body for to the param landing in it, and the query
// to staying empty.
func TestSendUnmodeledParams_EachVerbWithABody_AddsThemToTheBody(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			client, sent := unmodeledClient(t, http.StatusOK)

			req, err := client.NewRequest(method, "widgets/1", map[string]string{"color": "red"},
				[]gl.RequestOptionFunc{SendUnmodeledParams(UnmodeledParams{"shape": "round"})})
			if err != nil {
				t.Fatalf("NewRequest() error: %v", err)
			}
			if _, err = client.Do(req, nil); err != nil {
				t.Fatalf("Do() error: %v", err)
			}
			got := only(t, sent)
			if want := `{"color":"red","shape":"round"}`; got.method != method || got.body != want || len(got.query) != 0 {
				t.Errorf("sent %s body %s query %v, want %s body %s and no query", got.method, got.body, got.query, method, want)
			}
		})
	}
}

// TestSendUnmodeledParams_ARead_AddsThemToTheQuery holds the option to the
// query client-go encoded for a read: a list goes as key[], a nested object
// as key[sub], a key client-go already wrote is replaced rather than sent
// twice, and every other key stays.
func TestSendUnmodeledParams_ARead_AddsThemToTheQuery(t *testing.T) {
	client, sent := unmodeledClient(t, http.StatusOK)

	_, _, err := client.Groups.ListAllGroupMembers("g", &gl.ListGroupMembersOptions{
		Query: new("ada"), PerPage: 20,
	}, SendUnmodeledParams(UnmodeledParams{
		"query":             "grace",
		"state":             "active",
		"skip_users":        []int64{3, 5},
		"not[author_id]":    42,
		"not[labels]":       []string{"bug"},
		"with_seats":        new(false),
		"custom_attributes": map[string]any{"team": "core", "gone": nil, "deep": map[string]any{"ok": true}},
	}))
	// The stand-in answers an object where client-go expects a list, so the
	// call itself fails once the request has been sent.
	if err == nil {
		t.Fatal("ListAllGroupMembers() decoded an object as a list")
	}
	want := url.Values{
		"query": {"grace"}, "per_page": {"20"}, "state": {"active"}, "skip_users[]": {"3", "5"},
		"not[author_id]": {"42"}, "not[labels][]": {"bug"}, "with_seats": {"false"},
		"custom_attributes[team]": {"core"}, "custom_attributes[deep][ok]": {"true"},
	}
	if got := only(t, sent).query; !reflect.DeepEqual(got, want) {
		t.Errorf("query = %v, want %v", got, want)
	}
}

// TestSendUnmodeledParams_AnUpload_AddsFormFields holds the option to a
// multipart form: the params are further fields of the form client-go built,
// which still parses under the boundary its Content-Type names and still
// carries the file and the fields the option struct sent.
func TestSendUnmodeledParams_AnUpload_AddsFormFields(t *testing.T) {
	client, sent := unmodeledClient(t, http.StatusOK)

	_, _, err := client.ProjectImportExport.ImportFromFile(strings.NewReader("archive"), &gl.ImportFileOptions{Path: new("tool")},
		SendUnmodeledParams(UnmodeledParams{
			"overwrite":                true,
			"override_params[topics]":  []string{"go", "mcp"},
			"override_params[lfs]":     new(false),
			"override_params[ratio]":   1.5,
			"override_params[missing]": (*string)(nil),
		}))
	if err != nil {
		t.Fatalf("ImportFromFile() error: %v", err)
	}
	form := only(t, sent).form
	if form == nil {
		t.Fatal("the request carried no form")
	}
	want := map[string][]string{
		"path": {"tool"}, "overwrite": {"true"}, "override_params[topics][]": {"go", "mcp"},
		"override_params[lfs]": {"false"}, "override_params[ratio]": {"1.5"},
	}
	if !reflect.DeepEqual(form.Value, want) {
		t.Errorf("form = %v, want %v", form.Value, want)
	}
	if len(form.File["file"]) != 1 || form.File["file"][0].Size != int64(len("archive")) {
		t.Errorf("files = %+v, want the archive client-go wrote", form.File)
	}
}

// TestSendUnmodeledParams_ARetry_SendsThemAgain holds a request client-go
// retries to carrying the same params each time, since the body the option
// rewrites is the one every attempt is sent from.
func TestSendUnmodeledParams_ARetry_SendsThemAgain(t *testing.T) {
	client, sent := unmodeledClient(t, http.StatusTooManyRequests, http.StatusOK)

	if _, _, err := client.SystemHooks.AddHook(&gl.AddHookOptions{}, SendUnmodeledParams(UnmodeledParams{"name": "x"})); err != nil {
		t.Fatalf("AddHook() error: %v", err)
	}
	if len(*sent) != 2 || (*sent)[0].body != `{"name":"x"}` || (*sent)[1].body != `{"name":"x"}` {
		t.Errorf("sent %+v, want the same body twice", *sent)
	}
}

// TestSendUnmodeledParams_NothingSet_ReturnsNoOption holds an input whose
// unmodeled fields the caller left out to no option, so the request goes out
// exactly as client-go built it, and so does an [EachEntry] with no value in
// it, the one a handler builds from a list the caller did not give. The one
// empty value that is sent is a list the caller gave as empty, which says
// there are none.
func TestSendUnmodeledParams_NothingSet_ReturnsNoOption(t *testing.T) {
	unset := UnmodeledParams{
		"nil": nil, "pointer": (*bool)(nil), "list": []string(nil), "map": map[string]string(nil),
		"text": "", "number": int64(0), "flag": false, "struct": struct{ A string }{},
		"rules[id]": EachEntry{}, "rules[on]": EachEntry{nil, (*bool)(nil), 0, EachEntry{""}},
	}
	if SendUnmodeledParams(unset) != nil {
		t.Error("params left out returned an option, want nil")
	}
	if SendUnmodeledParams(nil) != nil {
		t.Error("no params returned an option, want nil")
	}
	req := bodyRequest(t, `{}`)
	unset["empty"] = []string{}
	if err := SendUnmodeledParams(unset)(req); err != nil {
		t.Fatalf("option error: %v", err)
	}
	if got := sentBody(t, req); got != `{"empty":[]}` {
		t.Errorf("body = %s, want the empty list alone", got)
	}
}

// TestSendUnmodeledParams_JSONBody_PlacesNestedKeys covers where a bracketed
// key lands in a JSON body: in an object client-go wrote, in one the option
// creates, in one another param of the same call set, and, through a list the
// body holds, one value of an [EachEntry] per entry, an entry whose value was
// left out kept as it was.
func TestSendUnmodeledParams_JSONBody_PlacesNestedKeys(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		params UnmodeledParams
		want   string
	}{
		{"an object already there", `{"a":{"b":1}}`, UnmodeledParams{"a[c]": 2}, `{"a":{"b":1,"c":2}}`},
		{"an object created on the way", `{}`, UnmodeledParams{"a[b][c]": "x"}, `{"a":{"b":{"c":"x"}}}`},
		{"an object the same call sets", `{}`, UnmodeledParams{"a": map[string]int{"b": 1}, "a[c]": 2}, `{"a":{"b":1,"c":2}}`},
		{"a key that is replaced", `{"a":1}`, UnmodeledParams{"a": 2}, `{"a":2}`},
		{"each entry of a list", `{"r":[{"n":"x"},{"n":"y"},{"n":"z"}]}`, UnmodeledParams{"r[id]": EachEntry{new(int64(7)), (*int64)(nil), 0}}, `{"r":[{"id":7,"n":"x"},{"n":"y"},{"n":"z"}]}`},
		{"each entry of a list, one of them false", `{"r":[{"n":"x"}]}`, UnmodeledParams{"r[on]": EachEntry{new(false)}}, `{"r":[{"n":"x","on":false}]}`},
		{"each entry of a list inside an object", `{"a":{"r":[{},{}]}}`, UnmodeledParams{"a[r][ids]": EachEntry{[]int{1, 2}, []int{}}}, `{"a":{"r":[{"ids":[1,2]},{"ids":[]}]}}`},
		{"each entry of a list inside each entry", `{"r":[{"s":[{},{}]},{}]}`, UnmodeledParams{"r[s][id]": EachEntry{EachEntry{1, 2}, EachEntry{}}}, `{"r":[{"s":[{"id":1},{"id":2}]},{}]}`},
		{"each entry of a list the same call sets", `{}`, UnmodeledParams{"r": []map[string]int{{"n": 1}}, "r[id]": EachEntry{7}}, `{"r":[{"id":7,"n":1}]}`},
		{"a large number is kept as written", `{"id":12345678901234567890}`, UnmodeledParams{"n": int64(9007199254740993)}, `{"id":12345678901234567890,"n":9007199254740993}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := bodyRequest(t, tt.body)
			if err := SendUnmodeledParams(tt.params)(req); err != nil {
				t.Fatalf("option error: %v", err)
			}
			if got := sentBody(t, req); got != tt.want {
				t.Errorf("body = %s, want %s", got, tt.want)
			}
		})
	}
}

// TestSendUnmodeledParams_WhatItCannotPlace_FailsTheRequest holds a param
// that has no place in the request to an error naming the param and never its
// value, which may be a secret, so the request is not sent without it.
func TestSendUnmodeledParams_WhatItCannotPlace_FailsTheRequest(t *testing.T) {
	const secret = "s3cret"
	form := func(boundary, end string) string {
		return "--" + boundary + "\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\n1" + end
	}
	tests := []struct {
		name   string
		method string
		body   string
		params UnmodeledParams
		want   string
	}{
		{"a body that is not an object", http.MethodPost, `[1]`, UnmodeledParams{"a": secret}, "decode the request body"},
		{"a value JSON cannot write", http.MethodPost, `{}`, UnmodeledParams{"a": make(chan int)}, "encode a"},
		{"a key that names nothing", http.MethodPost, `{}`, UnmodeledParams{"[]": secret}, `"[]" names no param`},
		{"a key inside a text", http.MethodPost, `{"a":"x"}`, UnmodeledParams{"a[b]": secret}, "place a[b]: a holds no object"},
		{"a key inside a text further in", http.MethodPost, `{"a":{"b":1}}`, UnmodeledParams{"a[b][c]": secret}, "place a[b][c]: b holds no object"},
		{"a key with an empty name in it", http.MethodPost, `{"a":[{}]}`, UnmodeledParams{"a[][b]": EachEntry{secret}}, `"a[][b]" names no param`},
		{"a key with an empty name in it, in a query", http.MethodGet, ``, UnmodeledParams{"a[]": []string{secret}}, `"a[]" names no param`},
		{"a key whose bracket is left open", http.MethodPost, `{}`, UnmodeledParams{"a[b": secret}, `"a[b" names no param`},
		{"one value for a list", http.MethodPost, `{"a":[{}]}`, UnmodeledParams{"a[b]": secret}, "place a[b]: a is a list, which takes an EachEntry"},
		{"one value for a list with no entries", http.MethodPost, `{"a":[]}`, UnmodeledParams{"a[b]": secret}, "place a[b]: a is a list, which takes an EachEntry"},
		{"a list value for a list", http.MethodPost, `{"a":[{}]}`, UnmodeledParams{"a[b]": []string{secret}}, "place a[b]: a is a list, which takes an EachEntry"},
		{"fewer values than entries", http.MethodPost, `{"a":[{},{}]}`, UnmodeledParams{"a[b]": EachEntry{secret}}, "place a[b]: a holds 2 entries, and the EachEntry has 1"},
		{"values for a list with no entries", http.MethodPost, `{"a":[]}`, UnmodeledParams{"a[b]": EachEntry{secret}}, "place a[b]: a holds 0 entries, and the EachEntry has 1"},
		{"values for a list the body leaves out", http.MethodPost, `{}`, UnmodeledParams{"a[b]": EachEntry{secret}}, "place a[b]: the body holds no list called a"},
		{"values for the entries of an object", http.MethodPost, `{"a":{}}`, UnmodeledParams{"a[b]": EachEntry{secret}}, "place a[b]: b is inside no list"},
		{"values for the entries of a whole param", http.MethodPost, `{"a":[{}]}`, UnmodeledParams{"a": EachEntry{secret}}, "place a: a is inside no list"},
		{"a list of texts", http.MethodPost, `{"a":["x"]}`, UnmodeledParams{"a[b]": EachEntry{secret}}, "place a[b]: an entry of a is no object"},
		{"a list entry with a text on the way", http.MethodPost, `{"a":[{"b":1}]}`, UnmodeledParams{"a[b][c]": EachEntry{secret}}, "place a[b][c]: b holds no object"},
		{"an entry JSON cannot write", http.MethodPost, `{"a":[{}]}`, UnmodeledParams{"a[b]": EachEntry{make(chan int)}}, "encode a[b]"},
		{"values for each entry in a query", http.MethodGet, ``, UnmodeledParams{"a[b]": EachEntry{secret}}, "a[b] is written into the entries of a list, which only a JSON body can carry"},
		{"values for each entry in a form", http.MethodPost, form("b", "\r\n--b--\r\n"), UnmodeledParams{"a[b]": EachEntry{secret}}, "a[b] is written into the entries of a list, which only a JSON body can carry"},
		{"a list of objects in a query", http.MethodGet, ``, UnmodeledParams{"a": []map[string]string{{"b": secret}}}, "a holds entries that are no single value"},
		{"a list of objects in a form", http.MethodPost, form("b", "\r\n--b--\r\n"), UnmodeledParams{"a": []map[string]string{{"b": secret}}}, "a holds entries that are no single value"},
		{"a list of lists in an object of a query", http.MethodGet, ``, UnmodeledParams{"a": map[string]any{"b": [][]string{{secret}}}}, "a[b] holds entries that are no single value"},
		{"a value a query cannot write", http.MethodGet, ``, UnmodeledParams{"a": make(chan int)}, "encode a"},
		{"a form left open", http.MethodPost, form("b", ""), UnmodeledParams{"a": secret}, "the form client-go built does not end"},
		{"a form under no boundary", http.MethodPost, form("b;", "\r\n--b;--\r\n"), UnmodeledParams{"a": secret}, "reopen the form"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := retryablehttp.NewRequest(tt.method, "https://gitlab.example.com/api/v4/x", []byte(tt.body))
			if err != nil {
				t.Fatalf("NewRequest() error: %v", err)
			}
			err = SendUnmodeledParams(tt.params)(req)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error %q names the value", err)
			}
		})
	}
}

// TestSendUnmodeledParams_ABodyItCannotRead_FailsTheRequest holds a body that
// cannot be read to an error, so the request is not sent without the params.
func TestSendUnmodeledParams_ABodyItCannotRead_FailsTheRequest(t *testing.T) {
	// retryablehttp calls the reader once when the request is built, to size
	// it, so the reader fails from its second call on.
	calls := 0
	req, err := retryablehttp.NewRequest(http.MethodPost, "https://gitlab.example.com/api/v4/x",
		retryablehttp.ReaderFunc(func() (io.Reader, error) {
			calls++
			if calls > 1 {
				return nil, io.ErrUnexpectedEOF
			}
			return strings.NewReader("{}"), nil
		}))
	if err != nil {
		t.Fatalf("NewRequest() error: %v", err)
	}
	err = SendUnmodeledParams(UnmodeledParams{"a": 1})(req)
	if err == nil || !strings.Contains(err.Error(), "read the request body") {
		t.Errorf("error = %v, want a read refusal", err)
	}
}
