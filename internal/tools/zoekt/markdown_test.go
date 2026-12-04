// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// markdown_test.go covers the tables and cards of the Zoekt actions: what
// each shows, the empty lists, the fields GitLab sends as null, and the
// escaping of the values GitLab authored.
package zoekt

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestFormatNodeListMarkdown_RowsAndEmptyList holds the node table to a row
// per node, its addresses escaped as text, and to the empty message.
func TestFormatNodeListMarkdown_RowsAndEmptyList(t *testing.T) {
	md := FormatNodeListMarkdown(NodeListOutput{Nodes: []Node{{ID: 2, IndexBaseURL: "http://zoekt:6060/|x", SearchBaseURL: "http://zoekt:6070/"}}})
	if missing := missingFrom(md, `| 2 | http\://zoekt:6060/&#124;x | http\://zoekt:6070/ |`, actionNodeNamespaceList); len(missing) > 0 {
		t.Errorf("table lacks %q:\n%s", missing, md)
	}
	if empty := FormatNodeListMarkdown(NodeListOutput{}); empty != toolutil.EmptyMessage("Zoekt nodes") {
		t.Errorf("empty = %q", empty)
	}
}

// TestFormatIndexedNamespaceListMarkdown_NullsAreBlank holds the namespace
// table to blank cells for what GitLab sent as null, and to the empty
// message.
func TestFormatIndexedNamespaceListMarkdown_NullsAreBlank(t *testing.T) {
	node, replicas := int64(2), int64(3)
	md := FormatIndexedNamespaceListMarkdown(IndexedNamespaceListOutput{Namespaces: []IndexedNamespace{
		{ID: 7, NamespaceID: 42, ZoektNodeID: &node, NumberOfReplicasOverride: &replicas},
		{ID: 8, NamespaceID: 43},
	}})
	if missing := missingFrom(md, "| 7 | 42 | 2 | 3 |", "| 8 | 43 |  |  |", actionNamespaceUpdate); len(missing) > 0 {
		t.Errorf("table lacks %q:\n%s", missing, md)
	}
	if empty := FormatIndexedNamespaceListMarkdown(IndexedNamespaceListOutput{}); empty != toolutil.EmptyMessage("indexed namespaces") {
		t.Errorf("empty = %q", empty)
	}
}

// TestFormatIndexedNamespaceMarkdown_ShowsTheOverrideOrNone holds the card
// to the override GitLab answered, and to "none" without one.
func TestFormatIndexedNamespaceMarkdown_ShowsTheOverrideOrNone(t *testing.T) {
	replicas := int64(3)
	set := FormatIndexedNamespaceMarkdown(IndexedNamespace{ID: 7, NamespaceID: 42, NumberOfReplicasOverride: &replicas})
	if missing := missingFrom(set, "42", "**Replicas Override**: 3", actionNodeList); len(missing) > 0 {
		t.Errorf("card lacks %q:\n%s", missing, set)
	}
	if unset := FormatIndexedNamespaceMarkdown(IndexedNamespace{ID: 7, NamespaceID: 42}); !strings.Contains(unset, "**Replicas Override**: none") {
		t.Errorf("card without an override:\n%s", unset)
	}
}

// missingFrom returns the wanted fragments text does not contain.
func missingFrom(text string, wants ...string) []string {
	var missing []string
	for _, want := range wants {
		if !strings.Contains(text, want) {
			missing = append(missing, want)
		}
	}
	return missing
}

// TestFormatProjectIndexMarkdown_ShowsTheJob holds the card to the job ID.
func TestFormatProjectIndexMarkdown_ShowsTheJob(t *testing.T) {
	if md := FormatProjectIndexMarkdown(ProjectIndexOutput{JobID: "abc"}); !strings.Contains(md, "`abc`") {
		t.Errorf("markdown = %s", md)
	}
}
