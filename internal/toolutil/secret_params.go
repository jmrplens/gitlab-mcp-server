// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// secret_params.go reads the `secret` struct tag an input type puts on the
// fields that carry a credential, and answers the two places that must know
// which those are: the served input schema, which marks each one writeOnly,
// and the safe-mode preview, which echoes a blocked call's arguments with each
// one replaced by [RedactedSecretValue].

package toolutil

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/url"
	"reflect"
	"strings"
	"unicode"
)

// SecretTag is the struct tag that declares an input field secret. It goes on
// the field that holds the value, at any depth: a field of a nested struct, of
// the struct a slice or a map holds, or of an embedded struct. Its value says
// what of the field is secret:
//
//   - [SecretTagWhole] (`secret:"true"`): the whole value, whatever its type.
//     A struct, slice or map field tagged so is redacted as one value, and an
//     embedded struct tagged so makes every member it promotes secret.
//   - [SecretTagValues]: every element of a list, or every value of an object
//     a Go map decodes from, with the object's keys left visible, for a map of
//     CI/CD variable names to their values.
//   - [SecretTagNames]: the members of a free-form object, at any depth, whose
//     names say they carry a credential ([IsCredentialName]), for a map passed
//     through to GitLab whose members the struct does not spell, such as an
//     integration's configuration or the application settings.
//   - [SecretTagURL]: the user information and the query values of a URL, which
//     is where a URL carries a credential (https://user:token@host/repo.git, or
//     the signature of a presigned object storage URL), keeping its scheme,
//     host and path visible.
//
// Any other value is read as [SecretTagWhole], so a mistyped mode redacts more
// rather than nothing.
const SecretTag = "secret"

// The values [SecretTag] takes.
const (
	SecretTagWhole  = "true"
	SecretTagValues = "values"
	SecretTagNames  = "names"
	SecretTagURL    = "url"
)

// secretNode is what one value of an input type holds that is secret. leaf
// says the whole value is; names that the object's members named like a
// credential are, at any depth; url that the value is a URL whose credentials
// are. Otherwise fields names the object members that are or hold one, by
// JSON name, and elem describes every element of an array or every value of
// an object a Go map decodes from. A type that holds no secret has no node at
// all, so a nil node is the common answer and costs nothing.
type secretNode struct {
	leaf   bool
	names  bool
	url    bool
	fields map[string]*secretNode
	elem   *secretNode
}

// secretTreeCache memoizes the tree of each input type, for the reason
// [inputSchemaCache] gives: the types are fixed at compile time and a preview
// or a schema asks for the same few hundred of them for the whole process.
var secretTreeCache OnceMap[reflect.Type, *secretNode]

// secretTree returns the secret tree of rt, nil when rt holds no secret field.
func secretTree(rt reflect.Type) *secretNode {
	if rt == nil {
		return nil
	}
	rt = derefType(rt)
	return secretTreeCache.Load(rt, func() *secretNode { return buildSecretTree(rt, map[reflect.Type]*secretNode{}) })
}

// buildSecretTree walks rt as encoding/json decodes into it and returns its
// node, nil when rt holds no secret. building holds the node of every struct
// type the walk is inside, so a type that refers to itself points back at its
// own node rather than being walked forever, and a secret any number of
// levels down a recursive value is still found. A member is walked only when
// [typeHoldsSecret] says its type reaches a secret, so the node a recursive
// reference points back at is never one that turns out to hold nothing.
func buildSecretTree(rt reflect.Type, building map[reflect.Type]*secretNode) *secretNode {
	rt = derefType(rt)
	if !typeHoldsSecret(rt, map[reflect.Type]bool{}) {
		return nil
	}
	if rt.Kind() != reflect.Struct {
		// typeHoldsSecret holds only for a struct, or for a slice, array or
		// map whose element does.
		return &secretNode{elem: buildSecretTree(rt.Elem(), building)}
	}
	if node, inside := building[rt]; inside {
		return node
	}
	node := &secretNode{fields: map[string]*secretNode{}}
	building[rt] = node
	defer delete(building, rt)
	for name, candidates := range jsonMembers(rt) {
		if child := dominantSecretNode(candidates, building); child != nil {
			node.fields[name] = child
		}
	}
	return node
}

// dominantSecretNode returns the node of the member encoding/json decodes a
// JSON name into, given the candidates [jsonMembers] left at the shallowest
// depth. A name two candidates share at that depth is one encoding/json may
// decode into either, so the most secret answer is the one that cannot leave
// the value echoed: a tagged candidate first, then one whose type holds a
// secret.
func dominantSecretNode(candidates []jsonMember, building map[reflect.Type]*secretNode) *secretNode {
	for _, candidate := range candidates {
		if candidate.mode != "" {
			return secretModeNode(candidate.mode, candidate.field.Type)
		}
	}
	for _, candidate := range candidates {
		if child := buildSecretTree(candidate.field.Type, building); child != nil {
			return child
		}
	}
	return nil
}

// secretModeNode returns the node a field of type ft tagged with mode has.
func secretModeNode(mode string, ft reflect.Type) *secretNode {
	switch mode {
	case SecretTagValues:
		switch derefType(ft).Kind() {
		case reflect.Slice, reflect.Array, reflect.Map:
			return &secretNode{elem: &secretNode{leaf: true}}
		}
	case SecretTagNames:
		return &secretNode{names: true}
	case SecretTagURL:
		return &secretNode{url: true}
	}
	return &secretNode{leaf: true}
}

// typeHoldsSecret reports whether a value of rt can hold a secret: a member
// tagged secret is reachable from it through members, elements and promoted
// embeds. seen ends the walk of a recursive type, which reaches nothing the
// first visit did not.
func typeHoldsSecret(rt reflect.Type, seen map[reflect.Type]bool) bool {
	rt = derefType(rt)
	switch rt.Kind() {
	case reflect.Struct:
		if seen[rt] {
			return false
		}
		seen[rt] = true
		holds := false
		for _, candidates := range jsonMembers(rt) {
			for _, candidate := range candidates {
				holds = holds || candidate.mode != "" || typeHoldsSecret(candidate.field.Type, seen)
			}
		}
		return holds
	case reflect.Slice, reflect.Array, reflect.Map:
		return typeHoldsSecret(rt.Elem(), seen)
	}
	return false
}

// jsonMember is one field encoding/json can decode a JSON name into: the
// field, how deep in promoted embeds it sits, and its secret mode, which an
// embed tagged secret gives every member it promotes.
type jsonMember struct {
	field reflect.StructField
	depth int
	mode  string
}

// jsonMembers returns the members encoding/json decodes into struct rt, by
// JSON name, promoting the members of an untagged embedded struct as
// encoding/json does: a name is the shallowest field that carries it, so a
// field of rt itself hides a promoted field of the same name. The candidates
// of a name are the ones at that shallowest depth, more than one only when
// two embeds promote the same name at the same depth.
func jsonMembers(rt reflect.Type) map[string][]jsonMember {
	members := map[string][]jsonMember{}
	collectJSONMembers(rt, 0, "", map[reflect.Type]bool{}, func(name string, member jsonMember) {
		current := members[name]
		switch {
		case len(current) == 0 || member.depth < current[0].depth:
			members[name] = []jsonMember{member}
		case member.depth == current[0].depth:
			members[name] = append(current, member)
		}
	})
	return members
}

// collectJSONMembers calls visit with every member of struct rt at depth,
// recursing into untagged embeds. inherited is the secret mode of the embed
// rt was promoted through, "" when none. embedding ends an embed cycle, which
// Go allows through a pointer.
func collectJSONMembers(rt reflect.Type, depth int, inherited string, embedding map[reflect.Type]bool, visit func(name string, member jsonMember)) {
	embedding[rt] = true
	defer delete(embedding, rt)
	for field := range rt.Fields() {
		if field.PkgPath != "" && !field.Anonymous {
			continue
		}
		jsonName := jsonFieldName(field)
		if jsonName == "-" {
			continue
		}
		mode := inherited
		if mode == "" {
			mode = fieldSecretMode(field)
		}
		if field.Anonymous && jsonName == "" {
			if embedded := derefType(field.Type); embedded.Kind() == reflect.Struct && !embedding[embedded] {
				collectJSONMembers(embedded, depth+1, mode, embedding, visit)
			}
			continue
		}
		visit(jsonName, jsonMember{field: field, depth: depth, mode: mode})
	}
}

// derefType strips every pointer from rt.
func derefType(rt reflect.Type) reflect.Type {
	for rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	return rt
}

// fieldSecretMode returns the [SecretTag] mode field declares, "" when it
// declares none and [SecretTagWhole] for a value that names no mode.
func fieldSecretMode(field reflect.StructField) string {
	value := strings.ToLower(strings.TrimSpace(field.Tag.Get(SecretTag)))
	switch value {
	case "", "false":
		return ""
	case SecretTagValues, SecretTagNames, SecretTagURL:
		return value
	}
	return SecretTagWhole
}

// IsSecretField reports whether field carries the [SecretTag] in any mode.
func IsSecretField(field reflect.StructField) bool {
	return fieldSecretMode(field) != ""
}

// credentialNameWords are the words of a member name that say the member
// carries a credential, matched against the name split into words.
var credentialNameWords = map[string]bool{
	"token": true, "tokens": true, "password": true, "passwords": true, "secret": true, "secrets": true,
	"passphrase": true, "credential": true, "credentials": true, "apikey": true, "cvc": true, "cvv": true,
	"jwt": true, "dsn": true,
}

// credentialNameSpellings are the multi-word spellings of a credential that
// no single word of the name says alone.
var credentialNameSpellings = []string{
	"api_key", "private_key", "access_key", "json_key", "card_number", "service_account_key", "secret_key",
	"client_key", "signing_key", "encryption_key", "webhook_url",
}

// credentialNameLastWords are the words that say a member carries a
// credential only when they end its name: a webhook is a URL whose path is
// the credential, and webhook_events is about one.
var credentialNameLastWords = map[string]bool{"webhook": true, "webhooks": true}

// credentialMetadataLastWords are the last words of a name that is about a
// credential rather than the credential itself: its ID, its expiry, its name,
// its type, its scopes or a switch.
var credentialMetadataLastWords = map[string]bool{
	"id": true, "ids": true, "at": true, "name": true, "names": true, "type": true, "types": true,
	"scope": true, "scopes": true, "enabled": true, "description": true, "days": true, "count": true,
}

// IsCredentialName reports whether a member name says the member carries a
// credential: one of its words is a credential word, it carries a
// credential's multi-word spelling, or it ends in webhook, and its last word
// does not make it metadata about one. The name is read in snake_case, with
// hyphens and camelCase read as word breaks, so apiKey and api-key read as
// api_key.
func IsCredentialName(name string) bool {
	normalized := credentialNameWordsOf(name)
	words := strings.Split(normalized, "_")
	last := words[len(words)-1]
	if credentialMetadataLastWords[last] {
		return false
	}
	if credentialNameLastWords[last] {
		return true
	}
	for _, word := range words {
		if credentialNameWords[word] {
			return true
		}
	}
	for _, spelling := range credentialNameSpellings {
		if strings.Contains(normalized, spelling) {
			return true
		}
	}
	return false
}

// credentialNameWordsOf lowercases name with its words separated by single
// underscores.
func credentialNameWordsOf(name string) string {
	var out strings.Builder
	var previous rune
	for _, r := range strings.TrimSpace(name) {
		switch {
		case r == '-' || r == '_' || r == ' ' || r == '.':
			r = '_'
		case unicode.IsUpper(r) && (unicode.IsLower(previous) || unicode.IsDigit(previous)):
			out.WriteByte('_')
		}
		out.WriteRune(unicode.ToLower(r))
		previous = r
	}
	return out.String()
}

// member returns the node of the object member key, matched as encoding/json
// matches a member to a field: the exact name, or failing that a name equal
// under Unicode case folding. A preview echoes what the client sent, and the
// handler would have decoded "Token" into the token field, so the preview
// must redact it under that spelling too.
func (n *secretNode) member(key string) *secretNode {
	if child, ok := n.fields[key]; ok {
		return child
	}
	for name, child := range n.fields {
		if strings.EqualFold(name, key) {
			return child
		}
	}
	return nil
}

// RedactSecretParams returns params with the value of every field rt declares
// secret replaced by [RedactedSecretValue], at any depth. params is left as it
// is, and returned unchanged when rt declares no secret or params carries none
// of them, so a call without a credential is echoed byte for byte.
//
// A secret that is absent, null, an empty string or an empty collection stays
// as it is, so the preview still shows what the call would have left unset. A
// value whose shape is not the one rt describes, such as a nested object sent
// as a JSON string, is redacted whole when the field holds a secret, since the
// handler would have decoded it and the preview cannot tell what is in it.
func RedactSecretParams(rt reflect.Type, params map[string]any) map[string]any {
	tree := secretTree(rt)
	if tree == nil || len(params) == 0 {
		return params
	}
	redacted, changed := redactSecretValue(params, tree)
	if !changed {
		return params
	}
	out, _ := redacted.(map[string]any)
	return out
}

// marshalRedactedArguments encodes the redacted arguments. It is a variable so
// a test can make it fail, which no value the decoder produced can.
var marshalRedactedArguments = json.Marshal

// RedactSecretArguments is [RedactSecretParams] for the raw arguments of a
// tool call. Arguments that are not a JSON object, or that carry no secret
// rt declares, are returned exactly as they came, so a client's own spelling
// survives; arguments that carried one are re-encoded with it redacted.
func RedactSecretArguments(rt reflect.Type, arguments json.RawMessage) json.RawMessage {
	tree := secretTree(rt)
	if tree == nil {
		return arguments
	}
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	decoder.UseNumber()
	var params map[string]any
	if decoder.Decode(&params) != nil || params == nil {
		return arguments
	}
	redacted, changed := redactSecretValue(params, tree)
	if !changed {
		return arguments
	}
	encoded, err := marshalRedactedArguments(redacted)
	if err != nil {
		// Every value came out of the decoder or is the placeholder string,
		// so this cannot fail; refusing to echo is still the safe answer.
		return json.RawMessage("null")
	}
	return encoded
}

// redactSecretValue redacts value as node describes it, and reports whether
// anything changed. A collection is copied only along the path to a secret.
func redactSecretValue(value any, node *secretNode) (any, bool) {
	switch {
	case emptySecretValue(value):
		return value, false
	case node.leaf:
		return RedactedSecretValue, true
	case node.url:
		if text, isText := value.(string); isText {
			return redactURLCredentials(text)
		}
	case node.names:
		if object, isObject := value.(map[string]any); isObject {
			return redactNamedCredentials(object)
		}
	default:
		switch typed := value.(type) {
		case map[string]any:
			if node.fields != nil {
				return redactSecretMembers(typed, node.member)
			}
			return redactSecretMembers(typed, func(string) *secretNode { return node.elem })
		case []any:
			if node.elem != nil {
				return redactSecretElements(typed, func(item any) (any, bool) { return redactSecretValue(item, node.elem) })
			}
		}
	}
	// The value is not the object, the array or the string the type
	// describes, yet the field holds a secret somewhere inside it.
	return RedactedSecretValue, true
}

// redactSecretMembers redacts the members of an object, each as the node
// childOf returns for its key describes it.
func redactSecretMembers(object map[string]any, childOf func(string) *secretNode) (any, bool) {
	var out map[string]any
	for key, item := range object {
		child := childOf(key)
		if child == nil {
			continue
		}
		redacted, changed := redactSecretValue(item, child)
		if !changed {
			continue
		}
		if out == nil {
			out = maps.Clone(object)
		}
		out[key] = redacted
	}
	if out == nil {
		return object, false
	}
	return out, true
}

// redactSecretElements redacts every element of an array with redact.
func redactSecretElements(items []any, redact func(any) (any, bool)) (any, bool) {
	var out []any
	for i, item := range items {
		redacted, changed := redact(item)
		if !changed {
			continue
		}
		if out == nil {
			out = append([]any(nil), items...)
		}
		out[i] = redacted
	}
	if out == nil {
		return items, false
	}
	return out, true
}

// redactNamedCredentials redacts, at any depth of a free-form object, every
// member whose name says it carries a credential ([IsCredentialName]) and
// whose value can: text, an object or an array. A switch or a number named
// like a credential, such as password_authentication_enabled_for_web, is
// about one and stays.
func redactNamedCredentials(value any) (any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		var out map[string]any
		for key, item := range typed {
			var redacted any
			var changed bool
			if IsCredentialName(key) && credentialCarrierValue(item) {
				redacted, changed = RedactedSecretValue, true
			} else {
				redacted, changed = redactNamedCredentials(item)
			}
			if !changed {
				continue
			}
			if out == nil {
				out = maps.Clone(typed)
			}
			out[key] = redacted
		}
		if out == nil {
			return value, false
		}
		return out, true
	case []any:
		return redactSecretElements(typed, redactNamedCredentials)
	}
	return value, false
}

// credentialCarrierValue reports whether a member value can carry a
// credential: text, an object or an array that is not empty. A boolean or a
// number cannot.
func credentialCarrierValue(value any) bool {
	if emptySecretValue(value) {
		return false
	}
	switch value.(type) {
	case string, map[string]any, []any:
		return true
	}
	return false
}

// redactURLCredentials redacts the user information and every query value of
// a URL, which is where a URL carries a credential, and keeps its scheme,
// host, path and query names. A URL that does not parse is redacted whole,
// since the preview cannot tell where its credential is.
func redactURLCredentials(raw string) (any, bool) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return RedactedSecretValue, true
	}
	changed := false
	if parsed.User != nil {
		parsed.User = url.User(RedactedSecretValue)
		changed = true
	}
	if parsed.RawQuery != "" {
		query := parsed.Query()
		for name := range query {
			query[name] = []string{RedactedSecretValue}
		}
		parsed.RawQuery = query.Encode()
		changed = true
	}
	if !changed {
		return raw, false
	}
	return parsed.String(), true
}

// emptySecretValue reports whether a secret value is one a preview may show:
// absent, null, an empty string or an empty collection.
func emptySecretValue(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return typed == ""
	case map[string]any:
		return len(typed) == 0
	case []any:
		return len(typed) == 0
	}
	return false
}

// markWriteOnlySecretFields marks writeOnly every property of schema that rt
// declares secret as a whole value, nested ones included, in the inline shape
// jsonschema-go reflects: an object's members under properties, an array's
// elements under items and a map's values under additionalProperties.
// writeOnly is JSON Schema's word for a value sent and never returned, which a
// credential is. A URL or a free-form object whose credentials are only part
// of it is not marked, since the rest of it is ordinary data.
func markWriteOnlySecretFields(schema map[string]any, rt reflect.Type) {
	markWriteOnlySecretNode(schema, secretTree(rt))
}

// markWriteOnlySecretNode marks the schema of one value as node describes it.
func markWriteOnlySecretNode(schema map[string]any, node *secretNode) {
	if node == nil || schema == nil {
		return
	}
	if node.leaf {
		schema["writeOnly"] = true
		return
	}
	if props, ok := schema["properties"].(map[string]any); ok {
		for name, child := range node.fields {
			if prop, isSchema := props[name].(map[string]any); isSchema {
				markWriteOnlySecretNode(prop, child)
			}
		}
	}
	if node.elem == nil {
		return
	}
	for _, key := range []string{"items", "additionalProperties"} {
		if nested, ok := schema[key].(map[string]any); ok {
			markWriteOnlySecretNode(nested, node.elem)
		}
	}
}
