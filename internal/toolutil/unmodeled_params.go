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
	"slices"
	"strconv"
	"strings"

	retryablehttp "github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// UnmodeledParams holds the params of one call client-go does not model, each
// under the key the live record spells it with: `log_failed_deliveries`, or
// `not[author_id]` for one nested in an object.
//
// A value is given as the input holds it. One the caller left out is not
// sent: nil, a nil pointer, slice or map, and the zero of a plain value, as
// omitempty leaves it out of an option struct. A pointer sends what it points
// to, a zero included, so an input that has to tell false or an empty text
// from a field left out carries a pointer here as it does in an option
// struct. A list that is empty and not nil is sent as [] in a JSON body, and
// leaves nothing to write in a query or a form.
type UnmodeledParams map[string]any

// SendUnmodeledParams returns the request option that adds params to a request
// client-go has built, where client-go puts the option struct of that request:
//
//   - the JSON body of a POST, a PUT or a PATCH. A nested key is written into
//     the object it names, created when it is missing. Where the body holds a
//     list there, the value is a list with one entry for each element, and a
//     nil entry leaves its element alone.
//   - further fields of the multipart form of an upload.
//   - the query of any other verb.
//
// A query and a form write a list as key[] once per element and an object as
// key[sub], which is how Rack reads them. Neither can carry a list of
// objects, which is refused.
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
	v := reflect.ValueOf(value)
	return !v.IsValid() || v.IsZero()
}

// unmodeledParam is one param with its value as JSON decodes it: nil, a bool,
// a json.Number, a string, a []any or a map[string]any.
type unmodeledParam struct {
	key   string
	value any
}

// encodeParams puts each value in the form JSON decodes it to, so a struct, a
// pointer and a type that writes its own JSON are placed the same way
// whatever carries them, sorted by key, which puts an object before the keys
// nested in it.
func encodeParams(given UnmodeledParams) ([]unmodeledParam, error) {
	sent := make([]unmodeledParam, 0, len(given))
	for _, key := range slices.Sorted(maps.Keys(given)) {
		raw, encodeErr := json.Marshal(given[key])
		value, decodeErr := decodeNumbers[any](raw)
		// What Marshal wrote always decodes, so the second error only ever
		// follows the first.
		if err := cmp.Or(encodeErr, decodeErr); err != nil {
			return nil, fmt.Errorf("encode %s: %w", key, err)
		}
		sent = append(sent, unmodeledParam{key: key, value: value})
	}
	return sent, nil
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
		path := keyPath(param.key)
		if len(path) == 0 {
			return fmt.Errorf("%q names no param", param.key)
		}
		if err = placeParam(body, path, param.value); err != nil {
			return fmt.Errorf("place %s: %w", param.key, err)
		}
	}
	return setJSONBody(req, body)
}

// keyPath splits a key into the names it nests: a, b and c for a[b][][c].
func keyPath(key string) []string {
	return strings.FieldsFunc(key, func(r rune) bool { return r == '[' || r == ']' })
}

// placeParam writes value under path in object, through the objects and the
// lists path names.
func placeParam(object map[string]any, path []string, value any) error {
	name, rest := path[0], path[1:]
	if len(rest) == 0 {
		object[name] = value
		return nil
	}
	switch held := object[name].(type) {
	case nil:
		created := map[string]any{}
		object[name] = created
		return placeParam(created, rest, value)
	case map[string]any:
		return placeParam(held, rest, value)
	case []any:
		return placeInEach(held, name, rest, value)
	}
	return fmt.Errorf("%s holds no object to write it in", name)
}

// placeInEach writes one entry of value under path in each element of the
// list called name.
func placeInEach(list []any, name string, path []string, value any) error {
	values, _ := value.([]any)
	if len(values) != len(list) {
		return fmt.Errorf("%s holds %d entries, and the value has to be a list with one for each", name, len(list))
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
