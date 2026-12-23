// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// nuget_test.go covers what the record of the builders does not reach in
// the nuget subcommand: the escaping of the .mcp/server.json printer.
package main

import (
	"bytes"
	"strings"
	"testing"
)

// TestWritePythonJSON_EmptyContainers_StayOnOneLine holds the printer to
// json.dumps(indent=2) on a list and an object with nothing in them, which
// it writes closed on the same line, beside ones that hold something.
func TestWritePythonJSON_EmptyContainers_StayOnOneLine(t *testing.T) {
	t.Parallel()

	doc, err := parseJSON([]byte(`{"a":[],"b":{},"c":[1,{"d":null}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	writePythonJSON(&out, doc, "\n")
	// json.dumps of the same document with indent=2, from Python 3.14.
	want := "{\n  \"a\": [],\n  \"b\": {},\n  \"c\": [\n    1,\n    {\n      \"d\": null\n    }\n  ]\n}"
	if out.String() != want {
		t.Errorf("writePythonJSON:\n got %s\nwant %s", out.String(), want)
	}
}

// TestNugetServerJSON_AmongOtherPackages_KeepsThisOnesEntryAlone verifies that the copy
// nuget.org reads carries this package's entry alone, stamped with the version
// being packed, beside packages of other registries and of another name, and
// that a manifest without exactly one is refused.
func TestNugetServerJSON_AmongOtherPackages_KeepsThisOnesEntryAlone(t *testing.T) {
	t.Parallel()

	const (
		ours   = `{"registryType":"nuget","identifier":"gitlab-mcp-server","version":"0.0.1"}`
		other  = `{"registryType":"nuget","identifier":"other","version":"0.0.1"}`
		pypi   = `{"registryType":"pypi","identifier":"gitlab-mcp-server","version":"0.0.1"}`
		refuse = "server.json must declare exactly one nuget package with identifier gitlab-mcp-server"
	)
	for _, tc := range []struct{ name, packages, refused string }{
		{name: "among others", packages: pypi + "," + other + "," + ours},
		{name: "none", packages: pypi + "," + other, refused: refuse},
		{name: "two", packages: ours + "," + ours, refused: refuse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			doc, err := parseJSON([]byte(`{"name":"io.test/x","packages":[` + tc.packages + `]}`))
			if err != nil {
				t.Fatal(err)
			}
			data, err := nugetServerJSON(doc, "9.8.7")
			if tc.refused != "" {
				if data != nil || err == nil || err.Error() != tc.refused {
					t.Errorf("nugetServerJSON = %q, %v; want %q", data, err, tc.refused)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			packed, err := parseJSON(data)
			if err != nil {
				t.Fatal(err)
			}
			want := strings.Replace(ours, "0.0.1", "9.8.7", 1)
			if kept := packed.field("packages").items; len(kept) != 1 || kept[0].compact() != want {
				t.Errorf("packages %s, want %s alone", packed.field("packages").compact(), want)
			}
		})
	}
}

// TestWritePythonString_EscapesAsEnsureASCIIDoes holds the printer to what
// Python's json.dumps wrote for a string holding every kind of character:
// the quote and the backslash, the five control characters named by letter,
// another control character, DEL, a character of the first plane past ASCII
// and one beyond it, as a surrogate pair, with the slash left as it is.
func TestWritePythonString_EscapesAsEnsureASCIIDoes(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	writePythonString(&out, "q\"b\\ n\n r\r t\t b\b f\f c\x01 d\x7f \xc3\xa9 \xe2\x80\x94 \U0001F600 /")
	// json.dumps of the same string, from Python 3.14.
	// Each % stands for a backslash and a u, written apart so the escape
	// stays an escape in this source.
	want := strings.ReplaceAll(`"q\"b\\ n\n r\r t\t b\b f\f c%0001 d%007f %00e9 %2014 %d83d%de00 /"`, "%", `\`+"u")
	if out.String() != want {
		t.Errorf("writePythonString:\n got %s\nwant %s", out.String(), want)
	}
}
