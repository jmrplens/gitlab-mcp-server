// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"io"
	"reflect"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
)

// UnsentOutputFields returns the fields of rt, the output type of an action,
// that an instance running build never sends and this server would state
// anyway, each by its path in JSON names as [TierPrunedFields] spells it. It is
// nil when there are none.
//
// A field client-go decodes into a plain bool or number, and the output writes
// whatever it holds, is published as false or 0 whether GitLab sent that or
// sent nothing. On an Enterprise Edition nothing here can tell the two apart,
// so a field a license decides is a pointer read off the captured response,
// left out when GitLab sent no such key, and is not one of these. Where the
// build decides, it tells them apart: on a Community Edition, what a `tier:` or
// a `build:` tag marks comes from the code only an Enterprise Edition has, and
// on an Enterprise Edition that is not GitLab.com, what `build:"gitlab.com"`
// marks is sent by GitLab.com alone. GitLab sent no such key there, and the
// answer must not state a value for it. A field the output leaves out when it
// is empty is not listed, since one that is there was sent.
func UnsentOutputFields(rt reflect.Type, build edition.Build) map[string]bool {
	var tier edition.Tier
	switch build {
	case edition.BuildCommunity:
		tier = edition.Free
	case edition.BuildEnterprise:
		// The tier is a license's, which decides nothing here: at the highest
		// one, what is left out is what the build alone withholds.
		tier = edition.Ultimate
	default:
		return nil
	}
	var unsent map[string]bool
	for path := range TierPrunedFields(rt, tier, build) {
		if !writesItsZero(rt, path) {
			continue
		}
		if unsent == nil {
			unsent = map[string]bool{}
		}
		unsent[path] = true
	}
	return unsent
}

// writesItsZero reports whether the field of rt that path leads to is written
// when it is empty: its JSON tag asks for no omission.
func writesItsZero(rt reflect.Type, path string) bool {
	names := strings.Split(path, ".")
	last := len(names) - 1
	for _, name := range names[:last] {
		rt = jsonFieldTypes(rt)[strings.TrimRight(name, listEntries)]
		for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice {
			rt = rt.Elem()
		}
	}
	return !strings.Contains(fieldTags(rt, "json")[names[last]], ",omit")
}

// withoutUnsentFields returns result without the fields route says its GitLab
// never sends ([ActionRoute.UnsentOutput]), where they hold nothing: a value
// there is one GitLab did send, and it stays. A result with nothing to leave
// out is returned as it came, its type included; any other as its JSON, its
// fields in the order they had, which still names its own resource when result
// did ([ResourceURIParamsProvider]), since the embed that runs next asks it.
func withoutUnsentFields(result any, route ActionRoute) any {
	if len(route.UnsentOutput) == 0 {
		return result
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		// The caller encodes it next and reports the same failure.
		return result
	}
	kept, dropped := dropEmptyMembers(encoded, route.UnsentOutput)
	if !dropped {
		return result
	}
	if provider, ok := result.(ResourceURIParamsProvider); ok {
		return namedDocument{RawMessage: kept, ResourceURIParamsProvider: provider}
	}
	return json.RawMessage(kept)
}

// namedDocument is the JSON of an output together with the resource the output
// named. It encodes as the JSON alone.
type namedDocument struct {
	json.RawMessage
	ResourceURIParamsProvider
}

// dropEmptyMembers returns document without the members unsent names whose
// value is false, 0, "" or null, and whether it left any out. A document that
// is not JSON comes back as it is.
func dropEmptyMembers(document []byte, unsent map[string]bool) ([]byte, bool) {
	// What is read here was written by encoding/json, or is a response carried
	// whole, and both options take what that encoder lets through.
	lenient := []jsontext.Options{jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true)}
	decoder := jsontext.NewDecoder(bytes.NewReader(document), lenient...)
	var kept bytes.Buffer
	encoder := jsontext.NewEncoder(&kept, lenient...)
	dropped := false
	for {
		token, err := decoder.ReadToken()
		if errors.Is(err, io.EOF) {
			return bytes.TrimSuffix(kept.Bytes(), []byte("\n")), dropped
		}
		if err != nil {
			return document, false
		}
		if within, length := decoder.StackIndex(decoder.StackDepth()); within == jsontext.KindBeginObject && length%2 == 1 && unsent[memberPath(decoder.StackPointer())] {
			// The name of a member this GitLab never sends: its value decides.
			name := token.Clone()
			value, valueErr := decoder.ReadValue()
			if valueErr != nil {
				return document, false
			}
			if isEmptyValue(value) {
				dropped = true
				continue
			}
			_ = encoder.WriteToken(name)
			_ = encoder.WriteValue(value)
			continue
		}
		// Every token comes from a document the decoder accepts, in order, so
		// the encoder has nothing to refuse.
		_ = encoder.WriteToken(token)
	}
}

// memberPath spells a JSON pointer as [TierPrunedFields] spells a path: names
// joined by dots, and an entry of a list as "[]" after the list's name.
func memberPath(pointer jsontext.Pointer) string {
	var path strings.Builder
	for name := range pointer.Tokens() {
		switch {
		case strings.Trim(name, "0123456789") == "":
			path.WriteString(listEntries)
			continue
		case path.Len() > 0:
			path.WriteByte('.')
		}
		path.WriteString(name)
	}
	return path.String()
}

// isEmptyValue reports whether value says nothing: false, 0, "" or null.
func isEmptyValue(value jsontext.Value) bool {
	switch string(value) {
	case "false", "0", `""`, "null":
		return true
	default:
		return false
	}
}
