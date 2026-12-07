// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// secret_params.go reads the `secret:"true"` struct tag an input type puts on
// the fields that carry a credential, and answers the two places that must
// know which those are: the served input schema, which marks each one
// writeOnly, and the safe-mode preview, which echoes a blocked call's
// arguments with each one replaced by [RedactedSecretValue].

package toolutil

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
	"strings"
)

// SecretTag is the struct tag that declares an input field secret:
// `secret:"true"`. It goes on the field that holds the value, at any depth: a
// field of a nested struct, of the struct a slice or a map holds, or of an
// embedded struct, as a whole field whatever its type. A struct, slice or map
// field tagged as a whole is redacted as one value.
const SecretTag = "secret"

// secretNode is what one value of an input type holds that is secret. leaf
// says the whole value is; otherwise fields names the object members that are
// or hold one, by JSON name, and elem describes every element of an array or
// every value of an object a Go map decodes from. A type that holds no secret
// has no node at all, so a nil node is the common answer and costs nothing.
type secretNode struct {
	leaf   bool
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
	switch rt.Kind() {
	case reflect.Struct:
		if node, inside := building[rt]; inside {
			return node
		}
		node := &secretNode{fields: map[string]*secretNode{}}
		building[rt] = node
		defer delete(building, rt)
		eachJSONMember(rt, map[reflect.Type]bool{}, func(name string, field reflect.StructField) {
			if IsSecretField(field) {
				node.fields[name] = &secretNode{leaf: true}
			} else if child := buildSecretTree(field.Type, building); child != nil {
				node.fields[name] = child
			}
		})
		return node
	case reflect.Slice, reflect.Array, reflect.Map:
		return &secretNode{elem: buildSecretTree(rt.Elem(), building)}
	}
	return nil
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
		eachJSONMember(rt, map[reflect.Type]bool{}, func(_ string, field reflect.StructField) {
			holds = holds || IsSecretField(field) || typeHoldsSecret(field.Type, seen)
		})
		return holds
	case reflect.Slice, reflect.Array, reflect.Map:
		return typeHoldsSecret(rt.Elem(), seen)
	}
	return false
}

// eachJSONMember calls visit with every member encoding/json decodes into
// struct rt, by JSON name, promoting the members of an untagged embedded
// struct as encoding/json does. embedding ends an embed cycle, which Go
// allows through a pointer.
func eachJSONMember(rt reflect.Type, embedding map[reflect.Type]bool, visit func(name string, field reflect.StructField)) {
	embedding[rt] = true
	for field := range rt.Fields() {
		if field.PkgPath != "" && !field.Anonymous {
			continue
		}
		jsonName := jsonFieldName(field)
		if jsonName == "-" {
			continue
		}
		if field.Anonymous && jsonName == "" {
			if embedded := derefType(field.Type); embedded.Kind() == reflect.Struct && !embedding[embedded] {
				eachJSONMember(embedded, embedding, visit)
			}
			continue
		}
		visit(jsonName, field)
	}
}

// derefType strips every pointer from rt.
func derefType(rt reflect.Type) reflect.Type {
	for rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	return rt
}

// IsSecretField reports whether field carries the `secret:"true"` tag.
func IsSecretField(field reflect.StructField) bool {
	return strings.EqualFold(strings.TrimSpace(field.Tag.Get(SecretTag)), "true")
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
	encoded, err := json.Marshal(redacted)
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
	if node.leaf {
		if emptySecretValue(value) {
			return value, false
		}
		return RedactedSecretValue, true
	}
	switch typed := value.(type) {
	case nil:
		return value, false
	case map[string]any:
		if node.fields != nil {
			return redactSecretMembers(typed, node.member)
		}
		return redactSecretMembers(typed, func(string) *secretNode { return node.elem })
	case []any:
		if node.elem == nil {
			break
		}
		var out []any
		for i, item := range typed {
			redacted, changed := redactSecretValue(item, node.elem)
			if !changed {
				continue
			}
			if out == nil {
				out = append([]any(nil), typed...)
			}
			out[i] = redacted
		}
		if out == nil {
			return value, false
		}
		return out, true
	}
	// The value is not the object or the array the type describes, yet the
	// field holds a secret somewhere inside it.
	if emptySecretValue(value) {
		return value, false
	}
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
// declares secret, nested ones included, in the inline shape jsonschema-go
// reflects: an object's members under properties, an array's elements under
// items and a map's values under additionalProperties. writeOnly is JSON
// Schema's word for a value sent and never returned, which a credential is.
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
