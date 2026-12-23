// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// unmodeled_params.go sends the params of a route client-go's option struct
// has no field for, on the request client-go builds. It is the one way a
// handler sends such a param, and docs/development/request-paths.md shows the
// pattern with the wait that retires it.

package toolutil

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"mime/multipart"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	retryablehttp "github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// UnmodeledParams holds the params of one call client-go does not model, each
// under the key the live record spells it with: `log_failed_deliveries`,
// `not[author_id]` for one nested in an object, or
// `entities[destination_name]` for one in each entry of a list. The record
// writes the last two alike, so what tells them apart is the value: the
// entries of a list take an [EachEntry]. A key with an empty name in it, such
// as `labels[]`, is refused: the spelling of a list is the option's to write.
//
// A value is given as the input holds it. One the caller left out is not
// sent: nil, a nil pointer, slice or map, and the zero of a plain value, as
// omitempty leaves it out of an option struct. A pointer sends what it points
// to, a zero included, so an input that has to tell false or an empty text
// from a field left out carries a pointer here as it does in an option
// struct. A list that is empty and not nil is sent as [] in a JSON body, and
// leaves nothing to write in a query or a form.
type UnmodeledParams map[string]any

// EachEntry is the value of a param GitLab takes in each entry of a list the
// JSON body already holds: one value per entry, in the list's order. One the
// caller left out leaves its entry alone, by the rule [UnmodeledParams]
// states, and an EachEntry with no value in it sends nothing, so a handler
// builds one from its input's list whether or not the caller gave that list.
// A list inside each entry takes an EachEntry of EachEntry.
type EachEntry []any

// SendUnmodeledParams returns the request option that adds params to a request
// client-go has built, where client-go puts the option struct of that request:
//
//   - the JSON body of a POST, a PUT or a PATCH. A nested key is written into
//     the object it names, created when it is missing, and an [EachEntry] into
//     the entries of the list it names, which the body has to hold already
//     with as many entries.
//   - further fields of the multipart form of an upload.
//   - the query of any other verb.
//
// A query and a form write a list as key[] once per element and an object as
// key[sub], which is how Rack reads them. Neither can carry a list of
// objects nor an [EachEntry], which are refused.
//
// The option is handed straight to the client-go call, so the route, the
// other options, the retries, the pagination and the context stay the call's
// own, and R-PARAM can read which params the call adds. Params the caller
// left out give no option, so the request goes out as client-go built it. One
// that has no place in the request fails it rather than being dropped, with an
// error that names the param and never its value.
//
// [EditJSONBody] is for the other case, a field client-go models and cannot
// send the way GitLab needs it.
func SendUnmodeledParams(params UnmodeledParams) gl.RequestOptionFunc {
	given := maps.Clone(params)
	maps.DeleteFunc(given, func(_ string, value any) bool { return leftOut(value) })
	if len(given) == 0 {
		return nil
	}
	return func(req *retryablehttp.Request) error {
		sent, err := encodeParams(given)
		if err != nil {
			return err
		}
		switch req.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
			return addToBody(req, sent)
		}
		return addToQuery(req, sent)
	}
}

// leftOut reports whether value is one the caller did not give.
func leftOut(value any) bool {
	if entries, isEach := value.(EachEntry); isEach {
		return !slices.ContainsFunc(entries, func(entry any) bool { return !leftOut(entry) })
	}
	v := reflect.ValueOf(value)
	return !v.IsValid() || v.IsZero()
}

// unmodeledParam is one param with the names its key nests and its value as
// JSON decodes it: nil, a bool, a json.Number, a string, a []any or a
// map[string]any, or an [EachEntry] of those.
type unmodeledParam struct {
	key   string
	path  []string
	value any
}

// encodeParams puts each value in the form JSON decodes it to, so a struct, a
// pointer and a type that writes its own JSON are placed the same way
// whatever carries them, sorted by key, which puts an object before the keys
// nested in it.
func encodeParams(given UnmodeledParams) ([]unmodeledParam, error) {
	sent := make([]unmodeledParam, 0, len(given))
	for _, key := range slices.Sorted(maps.Keys(given)) {
		path := keyPath(key)
		if path == nil {
			return nil, fmt.Errorf("%q names no param: write the key as the live record spells it, such as entities[destination_name]", key)
		}
		value, err := encodeValue(given[key])
		if err != nil {
			return nil, fmt.Errorf("encode %s: %w", key, err)
		}
		sent = append(sent, unmodeledParam{key: key, path: path, value: value})
	}
	return sent, nil
}

// encodeValue is value as JSON decodes it, or each value of an [EachEntry],
// where one the caller left out is nil.
func encodeValue(value any) (any, error) {
	entries, isEach := value.(EachEntry)
	if !isEach {
		raw, encodeErr := json.Marshal(value)
		decoded, decodeErr := decodeNumbers[any](raw)
		// What Marshal wrote always decodes, so the second error only ever
		// follows the first.
		return decoded, cmp.Or(encodeErr, decodeErr)
	}
	encoded := make(EachEntry, len(entries))
	for i, entry := range entries {
		if leftOut(entry) {
			continue
		}
		var err error
		if encoded[i], err = encodeValue(entry); err != nil {
			return nil, err
		}
	}
	return encoded, nil
}

// paramKey is the one spelling of a key: a name, then each name nested in it
// between brackets, none of them empty.
var paramKey = regexp.MustCompile(`^[^\[\]]+(\[[^\[\]]+\])*$`)

// keyPath splits a key into the names it nests, a, b and c for a[b][c], and
// is nil for one that is not spelled as [paramKey] says.
func keyPath(key string) []string {
	if !paramKey.MatchString(key) {
		return nil
	}
	return strings.FieldsFunc(key, func(r rune) bool { return r == '[' || r == ']' })
}

// formOpening starts every multipart body, and no JSON one.
var formOpening = []byte("--")

// addToBody writes params into the body of a write.
func addToBody(req *retryablehttp.Request, params []unmodeledParam) error {
	raw, err := req.BodyBytes()
	if err != nil {
		return fmt.Errorf("read the request body to add to it: %w", err)
	}
	if bytes.HasPrefix(raw, formOpening) {
		return addToForm(req, raw, params)
	}
	body, err := decodeBodyObject(raw)
	if err != nil {
		return err
	}
	for _, param := range params {
		if err = placeParam(body, param.path, param.value); err != nil {
			return fmt.Errorf("place %s: %w", param.key, err)
		}
	}
	return setJSONBody(req, body)
}

// placeParam writes value under path in object, through the objects and the
// lists path names. An [EachEntry] has to meet its list on the way: the option
// creates an object that is missing and never a list, whose entries only the
// handler knows.
func placeParam(object map[string]any, path []string, value any) error {
	name, rest := path[0], path[1:]
	held := object[name]
	entries, isEach := value.(EachEntry)
	switch {
	case isEach && len(rest) == 0:
		return fmt.Errorf("%s is inside no list, so an EachEntry has no entries to write in", name)
	case isEach && held == nil:
		return fmt.Errorf("the body holds no list called %s, so an EachEntry has no entries to write in", name)
	case len(rest) == 0:
		object[name] = value
		return nil
	}
	switch typed := held.(type) {
	case nil:
		created := map[string]any{}
		object[name] = created
		return placeParam(created, rest, value)
	case map[string]any:
		return placeParam(typed, rest, value)
	case []any:
		if !isEach {
			return fmt.Errorf("%s is a list, which takes an EachEntry with one value for each of its entries", name)
		}
		return placeInEach(typed, name, rest, entries)
	}
	return fmt.Errorf("%s holds no object to write it in", name)
}

// placeInEach writes one of values under path in each entry of the list
// called name.
func placeInEach(list []any, name string, path []string, values EachEntry) error {
	if len(values) != len(list) {
		return fmt.Errorf("%s holds %d entries, and the EachEntry has %d", name, len(list), len(values))
	}
	for i, entry := range values {
		if entry == nil {
			continue
		}
		object, isObject := list[i].(map[string]any)
		if !isObject {
			return fmt.Errorf("an entry of %s is no object to write it in", name)
		}
		if err := placeParam(object, path, entry); err != nil {
			return err
		}
	}
	return nil
}

// addToForm writes params as further fields of the multipart form client-go
// built, under the boundary the form already has: client-go names it in the
// Content-Type it sets after the options have run.
func addToForm(req *retryablehttp.Request, raw []byte, params []unmodeledParam) error {
	fields, err := flatten(params)
	if err != nil {
		return err
	}
	line, _, _ := bytes.Cut(raw, []byte("\r\n"))
	boundary := string(bytes.TrimPrefix(line, formOpening))
	open, closed := bytes.CutSuffix(raw, []byte("\r\n--"+boundary+"--\r\n"))
	if !closed {
		return errors.New("the form client-go built does not end with its boundary, so no field can be added to it")
	}
	form := bytes.NewBuffer(append(open, "\r\n"...))
	writer := multipart.NewWriter(form)
	if err = writer.SetBoundary(boundary); err != nil {
		return fmt.Errorf("reopen the form client-go built: %w", err)
	}
	// A buffer takes every write and SetBody takes a byte slice, so none of
	// these fails; they are joined rather than branched on so that no
	// impossible failure is left untested.
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		for _, value := range fields[key] {
			err = errors.Join(err, writer.WriteField(key, value))
		}
	}
	return errors.Join(err, writer.Close(), req.SetBody(form.Bytes()))
}

// addToQuery writes params into the query of a read, each in place of
// whatever client-go put under its key.
func addToQuery(req *retryablehttp.Request, params []unmodeledParam) error {
	fields, err := flatten(params)
	if err != nil {
		return err
	}
	query := req.URL.Query()
	maps.Copy(query, fields)
	req.URL.RawQuery = query.Encode()
	return nil
}

// flatten spells params the way a query and a form carry them.
func flatten(params []unmodeledParam) (url.Values, error) {
	fields := url.Values{}
	for _, param := range params {
		if err := flattenValue(fields, param.key, param.value); err != nil {
			return nil, err
		}
	}
	return fields, nil
}

// flattenValue adds value to fields under key. A null is nothing a query or a
// form can say, so it adds nothing.
func flattenValue(fields url.Values, key string, value any) error {
	switch typed := value.(type) {
	case EachEntry:
		return fmt.Errorf("%s is written into the entries of a list, which only a JSON body can carry", key)
	case map[string]any:
		for name, held := range typed {
			if err := flattenValue(fields, key+"["+name+"]", held); err != nil {
				return err
			}
		}
	case []any:
		for _, element := range typed {
			text, isText := fieldText(element)
			if !isText {
				return fmt.Errorf("%s holds entries that are no single value, which only a JSON body can carry", key)
			}
			fields.Add(key+"[]", text)
		}
	default:
		if text, isText := fieldText(typed); isText {
			fields.Add(key, text)
		}
	}
	return nil
}

// fieldText is the text a query and a form carry a single value as, and false
// for a null, a list and an object.
func fieldText(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case bool:
		return strconv.FormatBool(typed), true
	case json.Number:
		return typed.String(), true
	}
	return "", false
}
