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
	"encoding/json/jsontext"
	"maps"
	"net/url"
	"reflect"
	"regexp"
	"slices"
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
//     names say they carry a credential ([IsCredentialName]), and the
//     credentials of every value that is a URL, for a map passed through to
//     GitLab whose members the struct does not spell, such as an integration's
//     configuration or the application settings.
//   - [SecretTagURL]: the user information, the query values and the fragment
//     of a URL, which is where a URL carries a credential
//     (https://user:token@host/repo.git, the signature of a presigned object
//     storage URL, or an access_token in the fragment), keeping its scheme,
//     host and path visible. A URL it cannot read that way is redacted whole.
//   - [SecretTagByName]: the whole value of a field whose sibling name member
//     says it carries a credential ([IsCredentialName]), for a list of name and
//     value pairs, such as a pipeline schedule's inputs, where the credential's
//     name is a value of the object rather than a member name.
//
// Any other value is read as [SecretTagWhole], so a mistyped mode redacts more
// rather than nothing.
//
// Beside what a type declares, a preview reads every member the type does not
// declare, at any depth a struct describes, as [SecretTagNames] reads a
// free-form object, since a handler never decodes such a member and a client
// can still send a credential under it.
const SecretTag = "secret"

// The values [SecretTag] takes.
const (
	SecretTagWhole  = "true"
	SecretTagValues = "values"
	SecretTagNames  = "names"
	SecretTagURL    = "url"
	SecretTagByName = "by_name"
)

// secretNameMember is the member of an object whose value says, under
// [SecretTagByName], whether the object's tagged sibling is a credential.
const secretNameMember = "name"

// secretNode is what one value of an input type holds that is secret. leaf
// says the whole value is; names that the object's members named like a
// credential are, at any depth; url that the value is a URL whose credentials
// are; byName that the value is when its object's name member reads as a
// credential. Otherwise the value is an object a struct describes, whose
// fields name the members that are or hold one by JSON name and whose
// declared lists every member the struct decodes, or an array or an object a
// Go map decodes from, every element or value of which elem describes. holds
// says a declared secret is reachable from the value, which decides whether a
// value of an unexpected shape is redacted whole. A value that is no struct
// and holds none has no node at all.
type secretNode struct {
	leaf     bool
	names    bool
	url      bool
	byName   bool
	holds    bool
	fields   map[string]*secretNode
	declared []string
	elem     *secretNode
}

// secretTreeCache memoizes the tree of each input type, for the reason
// [inputSchemaCache] gives: the types are fixed at compile time and a preview
// or a schema asks for the same few hundred of them for the whole process.
var secretTreeCache OnceMap[reflect.Type, *secretNode]

// secretTree returns the secret tree of rt, nil when rt is not a struct and
// holds no secret field.
func secretTree(rt reflect.Type) *secretNode {
	if rt == nil {
		return nil
	}
	rt = derefType(rt)
	return secretTreeCache.Load(rt, func() *secretNode { return buildSecretTree(rt, map[reflect.Type]*secretNode{}) })
}

// buildSecretTree walks rt as encoding/json decodes into it and returns its
// node: one for every struct, which knows the members it declares, and for a
// slice, array or map of one, and nil for any other type. building holds the
// node of every struct type the walk is inside, so a type that refers to
// itself points back at its own node rather than being walked forever, and a
// secret any number of levels down a recursive value is still found. Whether
// a struct holds a secret is decided before its members are walked
// ([typeHoldsSecret]), so the node a recursive reference points back at
// already says so.
func buildSecretTree(rt reflect.Type, building map[reflect.Type]*secretNode) *secretNode {
	rt = derefType(rt)
	switch rt.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		elem := buildSecretTree(rt.Elem(), building)
		if elem == nil {
			return nil
		}
		return &secretNode{elem: elem, holds: elem.holds}
	case reflect.Struct:
	default:
		return nil
	}
	if node, inside := building[rt]; inside {
		return node
	}
	members := jsonMembers(rt)
	node := &secretNode{
		holds:    typeHoldsSecret(rt, map[reflect.Type]bool{}),
		fields:   map[string]*secretNode{},
		declared: slices.Sorted(maps.Keys(members)),
	}
	building[rt] = node
	defer delete(building, rt)
	for name, candidates := range members {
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
// secret, then one that is a struct with members of its own.
func dominantSecretNode(candidates []jsonMember, building map[reflect.Type]*secretNode) *secretNode {
	for _, candidate := range candidates {
		if candidate.mode != "" {
			return secretModeNode(candidate.mode, candidate.field.Type)
		}
	}
	var plain *secretNode
	for _, candidate := range candidates {
		child := buildSecretTree(candidate.field.Type, building)
		if child != nil && child.holds {
			return child
		}
		if plain == nil {
			plain = child
		}
	}
	return plain
}

// secretModeNode returns the node a field of type ft tagged with mode has.
func secretModeNode(mode string, ft reflect.Type) *secretNode {
	switch mode {
	case SecretTagValues:
		switch derefType(ft).Kind() {
		case reflect.Slice, reflect.Array, reflect.Map:
			return &secretNode{holds: true, elem: &secretNode{leaf: true, holds: true}}
		}
	case SecretTagNames:
		return &secretNode{names: true, holds: true}
	case SecretTagURL:
		return &secretNode{url: true, holds: true}
	case SecretTagByName:
		return &secretNode{byName: true, holds: true}
	}
	return &secretNode{leaf: true, holds: true}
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
	case SecretTagValues, SecretTagNames, SecretTagURL, SecretTagByName:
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
	"jwt": true, "dsn": true, "passwd": true, "pwd": true,
}

// credentialNameSpellings are the multi-word spellings of a credential that
// no single word of the name says alone: among them Pushover's user_key, which
// GitLab stores as a password, Diffblue Cover's license key, the Google IAP
// service account document the Prometheus integration takes, and a connection
// string, which carries the user and password it connects with.
var credentialNameSpellings = []string{
	"api_key", "private_key", "access_key", "json_key", "card_number", "service_account_key", "secret_key",
	"client_key", "signing_key", "encryption_key", "webhook_url", "service_account_json", "license_key",
	"user_key", "connection_string",
}

// credentialURLLastWords are the last words of a member name that say its
// value is a URL, or a list of them, which can carry the user and token it
// authenticates with even when its name says nothing of a credential.
var credentialURLLastWords = map[string]bool{"url": true, "urls": true, "uri": true, "uris": true}

// credentialNameLastWords are the words that say a member carries a
// credential only when they end its name: a webhook is a URL whose path is
// the credential, and webhook_events is about one; DB_PASS and SIM_PIN are
// the credential, and pass_user_identities_to_ci_jwt and pin_to_top are not;
// an Authorization or Bearer member is the header value that authenticates,
// and external_authorization_classification_label is a label.
var credentialNameLastWords = map[string]bool{
	"webhook": true, "webhooks": true, "pass": true, "pin": true, "authorization": true, "bearer": true,
}

// credentialMetadataLastWords are the last words of a name that is about a
// credential rather than the credential itself: its ID, its expiry or the
// deadline to rotate it, its name, its type, its scopes or a switch.
var credentialMetadataLastWords = map[string]bool{
	"id": true, "ids": true, "at": true, "deadline": true, "name": true, "names": true, "type": true, "types": true,
	"scope": true, "scopes": true, "enabled": true, "description": true, "days": true, "count": true,
}

// credentialSpellingsOverMetadata are the spellings that name a credential
// although their last word reads as metadata: a HashiCorp Vault AppRole's
// secret_id is the AppRole's password, not the ID of a secret, and CI inputs
// spell it VAULT_SECRET_ID.
var credentialSpellingsOverMetadata = []string{"secret_id"}

// IsCredentialName reports whether a member name says the member carries a
// credential: one of its words is a credential word, it carries a
// credential's multi-word spelling, or it ends in a word that is one only
// there ([credentialNameLastWords]), and its last word does not make it
// metadata about one, unless it ends in a spelling that is the credential
// whatever that word says ([credentialSpellingsOverMetadata]). The name is
// read in snake_case, with hyphens and camelCase read as word breaks, so
// apiKey and api-key read as api_key.
func IsCredentialName(name string) bool {
	normalized := credentialNameWordsOf(name)
	words := strings.Split(normalized, "_")
	last := words[len(words)-1]
	if endsInSpelling(normalized, credentialSpellingsOverMetadata) {
		return true
	}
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

// credentialNameEndsInCredential reports whether a member name ends in the
// credential it names, a credential word or spelling, rather than only
// mentioning one: password and pushover_user_key do, minimum_password_length
// does not. It decides whether a number under the name is the credential.
func credentialNameEndsInCredential(name string) bool {
	normalized := credentialNameWordsOf(name)
	words := strings.Split(normalized, "_")
	last := words[len(words)-1]
	if credentialNameWords[last] || credentialNameLastWords[last] {
		return true
	}
	for _, spelling := range credentialNameSpellings {
		if strings.HasSuffix(normalized, spelling) {
			return true
		}
	}
	return endsInSpelling(normalized, credentialSpellingsOverMetadata)
}

// endsInSpelling reports whether the normalized name is one of spellings or
// ends in one of them as whole words.
func endsInSpelling(normalized string, spellings []string) bool {
	return slices.ContainsFunc(spellings, func(spelling string) bool {
		return normalized == spelling || strings.HasSuffix(normalized, "_"+spelling)
	})
}

// isURLName reports whether a member name says its value is a URL or a list
// of them ([credentialURLLastWords]).
func isURLName(name string) bool {
	words := strings.Split(credentialNameWordsOf(name), "_")
	return credentialURLLastWords[words[len(words)-1]]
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

// declares reports whether the struct n describes decodes the object member
// key into one of its fields, matched as [secretNode.member] matches it.
func (n *secretNode) declares(key string) bool {
	return slices.ContainsFunc(n.declared, func(name string) bool { return strings.EqualFold(name, key) })
}

// objectMemberText returns the text of the object member key, matched as
// encoding/json matches it, and "" when it is absent or not text.
func objectMemberText(object map[string]any, key string) string {
	if text, isText := object[key].(string); isText {
		return text
	}
	for name, value := range object {
		if text, isText := value.(string); isText && strings.EqualFold(name, key) {
			return text
		}
	}
	return ""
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
// handler would have decoded it and the preview cannot tell what is in it. A
// member the struct does not declare, at any depth a struct describes, is read
// as a free-form object's member ([SecretTagNames]): a client can send a
// credential under a name the type never spells, and the preview echoes it.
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
// tool call. Arguments that carry no secret are returned exactly as they
// came, so a client's own spelling survives; arguments that carried one are
// re-encoded with it redacted. So are arguments that name an object member
// twice: encoding/json decodes the last occurrence, which is all the
// redaction sees, so the bytes may still carry a credential an earlier
// occurrence holds, and the re-encoded arguments are what the handler would
// have decoded.
//
// The arguments a raw tool handler receives are not validated, so they may
// not be an object at all. Absent arguments and null carry nothing and are
// returned as they came. An object sent as a JSON string, which some clients
// do, is decoded and redacted as the object it holds, and echoed as that
// object once something in it was redacted, or as the string it came in when
// nothing was. Anything else, an array, a scalar or bytes that do not parse, is
// echoed as null when rt declares a secret, since the preview cannot tell
// where in it a credential would be.
func RedactSecretArguments(rt reflect.Type, arguments json.RawMessage) json.RawMessage {
	tree := secretTree(rt)
	if tree == nil {
		return arguments
	}
	trimmed := bytes.TrimSpace(arguments)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return arguments
	}
	var wrapped string
	if json.Unmarshal(trimmed, &wrapped) == nil {
		if redacted := RedactSecretArguments(rt, json.RawMessage(wrapped)); string(redacted) != wrapped {
			return redacted
		}
		return arguments
	}
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	decoder.UseNumber()
	var params map[string]any
	if decoder.Decode(&params) != nil || params == nil {
		return json.RawMessage("null")
	}
	redacted, changed := redactSecretValue(params, tree)
	// json.RawMessage is jsontext.Value, whose IsValid refuses an object that
	// names a member twice.
	if !changed && arguments.IsValid(jsontext.AllowInvalidUTF8(true)) {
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
				return redactStructMembers(typed, node)
			}
			return redactSecretMembers(typed, func(_ string, item any) (any, bool) { return redactSecretValue(item, node.elem) })
		case []any:
			if node.elem != nil {
				return redactSecretElements(typed, func(item any) (any, bool) { return redactSecretValue(item, node.elem) })
			}
		}
	}
	if !node.holds {
		// A struct holding no declared secret, sent in a shape the handler
		// would refuse to decode: nothing in it is known to be a credential.
		return value, false
	}
	// The value is not the object, the array or the string the type
	// describes, yet the field holds a secret somewhere inside it.
	return RedactedSecretValue, true
}

// redactStructMembers redacts the members of an object the struct node
// describes: a declared member as its field's node describes it, one tagged
// [SecretTagByName] whole when the object's name member reads as a
// credential and otherwise as a free-form member under that name, so a
// remote_url's user information is redacted as it would be in a free-form
// map, and a member the struct does not declare as a free-form object's
// member ([redactNamedMember]).
func redactStructMembers(object map[string]any, node *secretNode) (any, bool) {
	return redactSecretMembers(object, func(key string, item any) (any, bool) {
		child := node.member(key)
		switch {
		case child != nil && child.byName:
			if emptySecretValue(item) {
				return item, false
			}
			name := objectMemberText(object, secretNameMember)
			if !IsCredentialName(name) {
				return redactNamedMember(name, item)
			}
			return RedactedSecretValue, true
		case child != nil:
			return redactSecretValue(item, child)
		case node.declares(key):
			return item, false
		}
		return redactNamedMember(key, item)
	})
}

// redactSecretMembers redacts the members of an object, each with redact.
func redactSecretMembers(object map[string]any, redact func(key string, item any) (any, bool)) (any, bool) {
	var out map[string]any
	for key, item := range object {
		redacted, changed := redact(key, item)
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

// urlText matches text that is a URL with a scheme and an authority, or a
// comma-separated list of them, and nothing else: a sentence that mentions
// one is prose, and a pattern such as ^https://.* starts with no scheme.
var urlText = regexp.MustCompile(`^\s*[A-Za-z][A-Za-z0-9+.-]*://\S+(?:,\s+[A-Za-z][A-Za-z0-9+.-]*://\S+)*\s*$`)

// redactNamedCredentials redacts, at any depth of a free-form object, every
// member [redactNamedMember] reads as a credential, and the credentials of
// every value that is itself a URL ([urlText]), which it can carry under a
// name that says nothing of one, such as an endpoint or a host.
func redactNamedCredentials(value any) (any, bool) {
	switch typed := value.(type) {
	case string:
		if urlText.MatchString(typed) {
			return redactURLCredentials(typed)
		}
	case map[string]any:
		return redactSecretMembers(typed, redactNamedMember)
	case []any:
		return redactSecretElements(typed, redactNamedCredentials)
	}
	return value, false
}

// redactNamedMember redacts one member of a free-form object by its name: the
// whole value when the name says it carries a credential ([IsCredentialName])
// and the value can ([credentialCarrierValue]), the credentials of a URL
// ([redactURLCredentials]) when the name says the value is one ([isURLName]),
// whatever its shape, and otherwise whatever the value holds at any depth, a
// URL under any other name included.
func redactNamedMember(key string, item any) (any, bool) {
	if IsCredentialName(key) {
		if credentialCarrierValue(key, item) {
			return RedactedSecretValue, true
		}
		return item, false
	}
	if isURLName(key) {
		if text, isText := item.(string); isText {
			return redactURLCredentials(text)
		}
		if items, isList := item.([]any); isList {
			return redactSecretElements(items, redactURLElement)
		}
	}
	return redactNamedCredentials(item)
}

// redactURLElement redacts the credentials of one element of a list of URLs,
// and reads any element that is not text as a free-form value.
func redactURLElement(item any) (any, bool) {
	if text, isText := item.(string); isText {
		return redactURLCredentials(text)
	}
	return redactNamedCredentials(item)
}

// credentialCarrierValue reports whether value, under a member name that reads
// as a credential, is the credential: text, an object or an array that is not
// empty, or a number when the name ends in the credential it names
// ([credentialNameEndsInCredential]), such as a password or a PIN sent as a
// number. A switch never is, nor a number under a name that only mentions a
// credential, such as minimum_password_length, which is a figure about one.
func credentialCarrierValue(name string, value any) bool {
	if emptySecretValue(value) {
		return false
	}
	switch value.(type) {
	case string, map[string]any, []any:
		return true
	case float64, json.Number:
		return credentialNameEndsInCredential(name)
	}
	return false
}

// redactURLCredentials redacts the user information, every query value and
// the fragment of a URL, which is where a URL carries a credential (an OAuth
// implicit grant answers its access_token in the fragment), and keeps its
// scheme, host, path and query names. A URL it cannot read is redacted whole,
// since the preview cannot tell where its credential is: one that does not
// parse, one url.Parse reads as opaque, such as the scheme-less remote
// oauth2:glpat-...@gitlab.com/g/r.git whose token lands in the opaque part,
// and one with no host whose text holds an @, such as glpat-...@gitlab.com/r
// or https:/user:token@host/r, whose user information lands in the path.
//
// A comma-separated list of URLs, which GitLab takes for a setting such as
// elasticsearch_url, would parse as one URL whose path holds the rest, so a
// second address's user information would pass. A value whose comma-separated
// parts each name a scheme (://) is redacted part by part, unless a query or a
// fragment opens before its last comma, which may be that query's value
// running on, and then it is redacted whole; one with a comma and an @ after
// it that is not such a list is redacted whole too, since where its credential
// ends cannot be told; and any other value with a comma, such as a query value
// 1,2, is read as the one URL it is.
func redactURLCredentials(raw string) (any, bool) {
	if _, after, listed := strings.Cut(raw, ","); listed {
		parts := strings.Split(raw, ",")
		if everyPartNamesAScheme(parts) {
			// A query or a fragment before the last comma may hold that comma
			// itself, as ?token=a,https://b/c does, so which part is an address
			// and which the rest of a value cannot be told, and the whole is
			// redacted rather than split where a value may continue.
			if strings.ContainsAny(raw[:strings.LastIndex(raw, ",")], "?#") {
				return RedactedSecretValue, true
			}
			return redactURLList(raw, parts)
		}
		if strings.Contains(after, "@") {
			return RedactedSecretValue, true
		}
	}
	return redactOneURL(raw)
}

// everyPartNamesAScheme reports whether every part of a comma-separated
// value names a scheme, which is what makes it a list of URLs.
func everyPartNamesAScheme(parts []string) bool {
	for _, part := range parts {
		if !strings.Contains(part, "://") {
			return false
		}
	}
	return true
}

// redactURLList redacts each URL of raw, the comma-separated list parts
// splits, keeping the white space around each, and joins them back.
func redactURLList(raw string, parts []string) (any, bool) {
	changed := false
	for i, part := range parts {
		trimmed := strings.TrimSpace(part)
		redacted, did := redactOneURL(trimmed)
		if !did {
			continue
		}
		start := strings.Index(part, trimmed)
		parts[i] = part[:start] + redacted + part[start+len(trimmed):]
		changed = true
	}
	if !changed {
		return raw, false
	}
	return strings.Join(parts, ","), true
}

// redactOneURL redacts the credentials of one URL as [redactURLCredentials]
// describes.
func redactOneURL(raw string) (string, bool) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Opaque != "" || (parsed.Host == "" && strings.Contains(raw, "@")) {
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
	if parsed.Fragment != "" {
		parsed.Fragment = RedactedSecretValue
		parsed.RawFragment = ""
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
	if node == nil || !node.holds || schema == nil {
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
