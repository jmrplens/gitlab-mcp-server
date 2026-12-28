// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package epicworkitems

// Widgets are the widgets of a work item, read by a document that selects one
// connection, of type C, on one type of widget. Each is a map of the fields
// GitLab answered, since that is what tells a widget of another type, answered
// {}, from the one asked about with its connection null: a struct field is nil
// for both.
type Widgets[C any] []map[string]*C

// Connection is the connection under field of the widget that has it, and
// absent when no widget does. One GitLab answered null is the zero C, whose
// list of nodes is nil like that of a connection with a null list: neither was
// read, and neither is an empty list.
func (w Widgets[C]) Connection(field string, absent C) C {
	for _, widget := range w {
		connection, answered := widget[field]
		if !answered {
			continue
		}
		if connection == nil {
			var unread C
			return unread
		}
		return *connection
	}
	return absent
}
