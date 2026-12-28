// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package epicworkitems

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestWidgetsConnection_NullAndAbsent_AreToldApart verifies that a connection
// GitLab answered null is not the one a work item without the widget gets,
// wherever the widget comes among the others.
func TestWidgetsConnection_NullAndAbsent_AreToldApart(t *testing.T) {
	type connection struct {
		Nodes []int `json:"nodes"`
	}
	absent := connection{Nodes: []int{}}
	tests := []struct {
		name, widgets string
		want          connection
	}{
		{"no widgets", `null`, absent},
		{"widgets of other types", `[{},null,{}]`, absent},
		{"a null connection", `[{},{"labels":null},{}]`, connection{}},
		{"a connection with a null list", `[{"labels":{"nodes":null}}]`, connection{}},
		{"an empty connection", `[{"labels":{"nodes":[]}}]`, connection{Nodes: []int{}}},
		{"a connection with nodes", `[{},{"labels":{"nodes":[3,4]}},{}]`, connection{Nodes: []int{3, 4}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var widgets Widgets[connection]
			if err := json.Unmarshal([]byte(tt.widgets), &widgets); err != nil {
				t.Fatalf("Unmarshal(%s) error = %v", tt.widgets, err)
			}
			if got := widgets.Connection("labels", absent); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Connection() = %#v, want %#v", got, tt.want)
			}
		})
	}
}
