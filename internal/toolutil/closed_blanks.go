// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
)

// ClosedBlanks knows the parameters of one action that a call leaves out by
// giving them blank although their schema closes them to a set of values: an
// optional one whose handler decodes an empty string, or a null, to what it
// decodes an absent key to. A client that fills every field of a form sends
// them so, and every surface read such a call as the parameter left out until
// the set was published, since when a surface that holds a call to its schema
// refused it with the values. No enum may list the blank instead, because
// Gemini refuses a whole request for a null or an empty member (issue 1508),
// so the surfaces that hold a call to a schema drop these keys first
// ([ClosedBlanks.LeaveOut], [ClosedBlanks.LeaveOutOf]).
//
// It is decided by the Go type the parameter decodes into, so nothing a
// handler could tell from an absence is dropped: an empty string for a
// pointer, which a handler sends as given, and a null for a [Nullable], which
// asks for a removal, stay in the call and the schema judges them. So does a
// blank given for a required parameter, or as an element of a list, neither
// of which leaves anything out.
type ClosedBlanks struct {
	root *blankNode
}

// blankNode is what [ClosedBlanks] knows of one value of a call: whether an
// empty string or a null given for it leaves it out, and the nodes of the
// properties and items below it that know something.
type blankNode struct {
	text, null bool
	properties map[string]*blankNode
	items      *blankNode
}

// ClosedBlanksOf reads what the action of route leaves out when it is given
// blank, from its input schema and the type its handler decodes into.
func ClosedBlanksOf(route ActionRoute) ClosedBlanks {
	return ClosedBlanks{root: blankNodeOf(route.InputSchema, route.InputType)}
}

// blankNodeOf returns what schema and the type target it decodes into say of
// the values below them, or nil when no optional property there is closed to
// a set of strings.
func blankNodeOf(schema map[string]any, target reflect.Type) *blankNode {
	node := &blankNode{properties: map[string]*blankNode{}}
	properties, _ := schema["properties"].(map[string]any)
	required := requiredParamNames(schema)
	for name, fieldType := range jsonFieldTypes(target) {
		// A field the schema does not hold ends the walk, which a type that
		// contains itself would otherwise never do.
		property, served := properties[name].(map[string]any)
		if !served {
			continue
		}
		if ServableEnum(property["enum"]) && !slices.Contains(required, name) {
			// A set of strings closes one value, with nothing below it to read.
			node.properties[name] = &blankNode{
				text: fieldType.Kind() == reflect.String,
				null: fieldType.Kind() == reflect.Pointer,
			}
			continue
		}
		if child := blankNodeOf(property, fieldType); child != nil {
			node.properties[name] = child
		}
	}
	if items, isList := schema["items"].(map[string]any); isList && target != nil {
		if list := derefType(target); list.Kind() == reflect.Slice {
			node.items = blankNodeOf(items, list.Elem())
		}
	}
	if len(node.properties) == 0 && node.items == nil {
		return nil
	}
	return node
}

// LeaveOut returns params without the keys that leave their parameter out by
// giving it blank, and params itself when it holds none. The caller's map is
// never written to.
func (c ClosedBlanks) LeaveOut(params map[string]any) map[string]any {
	kept, changed := c.root.leaveOut(params)
	if !changed {
		return params
	}
	object, _ := kept.(map[string]any)
	return object
}

// LeaveOutOf is [ClosedBlanks.LeaveOut] over the arguments of a tool call as
// the client sent them, which it returns untouched when nothing in them is
// left out or they are not a JSON object. Numbers keep the digits they were
// written with.
func (c ClosedBlanks) LeaveOutOf(arguments json.RawMessage) json.RawMessage {
	if c.root == nil || !bytes.Contains(arguments, []byte(`""`)) && !bytes.Contains(arguments, []byte("null")) {
		return arguments
	}
	var params map[string]any
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	decoder.UseNumber()
	if decoder.Decode(&params) != nil {
		return arguments
	}
	kept, changed := c.root.leaveOut(params)
	if !changed {
		return arguments
	}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(kept) //nolint:errchkjson // what a decoder just read always encodes, and a buffer takes every write
	return bytes.TrimSpace(encoded.Bytes())
}

// leaveOut returns value without the blank keys below it and whether there
// was any, copying each object and list on the way to one.
func (n *blankNode) leaveOut(value any) (any, bool) {
	if n == nil {
		return value, false
	}
	switch typed := value.(type) {
	case map[string]any:
		return n.leaveOutOfObject(typed)
	case []any:
		var kept []any
		for i, item := range typed {
			rest, changed := n.items.leaveOut(item)
			if !changed {
				continue
			}
			if kept == nil {
				kept = slices.Clone(typed)
			}
			kept[i] = rest
		}
		if kept != nil {
			return kept, true
		}
	}
	return value, false
}

// leaveOutOfObject is [blankNode.leaveOut] for an object.
func (n *blankNode) leaveOutOfObject(object map[string]any) (any, bool) {
	var kept map[string]any
	for name, value := range object {
		property := n.properties[name]
		if property == nil {
			continue
		}
		blank := property.text && value == "" || property.null && value == nil
		below, changed := property.leaveOut(value)
		if !blank && !changed {
			continue
		}
		if kept == nil {
			kept = maps.Clone(object)
		}
		if blank {
			delete(kept, name)
		} else {
			kept[name] = below
		}
	}
	if kept == nil {
		return object, false
	}
	return kept, true
}
