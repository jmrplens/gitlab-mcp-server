// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// streaming_config_test.go holds the config of a destination to the rules of
// GitLab's schemas, value by value at each limit, and to never naming a value
// it refuses.

package auditevents

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// TestReadStreamConfig_ReadsBothShapes reads a config GitLab answered as an
// object and as the text of one, and refuses anything else without quoting it.
func TestReadStreamConfig_ReadsBothShapes(t *testing.T) {
	want := streamConfig{URL: "https://a.example", Headers: map[string]streamConfigHeader{"X": {Value: "v", Active: true}}}
	object := `{"url":"https://a.example","headers":{"X":{"value":"v","active":true}}}`
	text, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string]string{"object": object, "text": string(text)} {
		t.Run(name, func(t *testing.T) {
			if got, readErr := readStreamConfig(json.RawMessage(raw)); readErr != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("readStreamConfig() = %+v, %v, want %+v", got, readErr, want)
			}
		})
	}
	for name, raw := range map[string]string{"list": `["sent-token"]`, "word": `"sent-token"`, "empty text": `""`, "null": `null`, "nothing": ``} {
		t.Run(name, func(t *testing.T) {
			got, readErr := readStreamConfig(json.RawMessage(raw))
			if readErr == nil || !reflect.DeepEqual(got, streamConfig{}) {
				t.Fatalf("readStreamConfig() = %+v, %v, want an error", got, readErr)
			}
			assertNoSecret(t, "the error", readErr.Error())
		})
	}
}

// TestStreamSettings_Check_HoldsEachValueToGitLabsRule sends each setting at
// the edge of what GitLab's schema accepts and just past it.
func TestStreamSettings_Check_HoldsEachValueToGitLabsRule(t *testing.T) {
	set := map[string]func(*StreamSettings, string){
		"url":               func(s *StreamSettings, v string) { s.URL = &v },
		"access_key_id":     func(s *StreamSettings, v string) { s.AccessKeyID = &v },
		"bucket_name":       func(s *StreamSettings, v string) { s.BucketName = &v },
		"aws_region":        func(s *StreamSettings, v string) { s.AWSRegion = &v },
		"google_project_id": func(s *StreamSettings, v string) { s.GoogleProjectID = &v },
		"client_email":      func(s *StreamSettings, v string) { s.ClientEmail = &v },
		"log_id":            func(s *StreamSettings, v string) { s.LogID = &v },
	}
	long := func(prefix, fill string, total int) string { return prefix + strings.Repeat(fill, total-len(prefix)) }
	cases := map[string]struct{ accepted, refused []string }{
		"url": {
			accepted: []string{"http://a", "https://a.example/x?y=z", "$SIEM_URL", long("https://", "a", 255)},
			refused:  []string{"", "ftp://a", "https://", "$1", long("https://", "a", 256), "https://a.example/?token=REDACTED"},
		},
		"access_key_id": {
			accepted: []string{long("", "A", 16), long("", "_", 128)},
			refused:  []string{"", long("", "A", 15), long("", "A", 129), long("-", "A", 16)},
		},
		"bucket_name": {
			accepted: []string{"a", "9.logs-x", long("", "b", 63)},
			refused:  []string{"", "A", "-a", ".a", long("", "b", 64), "a_b"},
		},
		"aws_region": {
			accepted: []string{"a", "us-east-1", " us-east-1 ", long("", "r", 50)},
			refused:  []string{"", " ", "-us", "us-", "US", long("", "r", 51)},
		},
		"google_project_id": {
			accepted: []string{"abcdef", long("", "p", 30), "a-1-2b"},
			refused:  []string{"", "abcde", long("", "p", 31), "1bcdef", "abcde-", "Abcdef"},
		},
		"client_email": {
			accepted: []string{"a@b", long("", "e", 254), long("", "é", 254)},
			refused:  []string{"", long("", "e", 255)},
		},
		"log_id": {
			accepted: []string{"", "audit-events", "a/b_c.d", long("", "l", 511)},
			refused:  []string{" ", "a b", long("", "l", 512)},
		},
	}
	if len(cases) != len(streamSettings) {
		t.Fatalf("%d settings are tried, want every one of the %d", len(cases), len(streamSettings))
	}
	for name, tt := range cases {
		for _, value := range tt.accepted {
			t.Run(name+" accepts "+value, func(t *testing.T) {
				var settings StreamSettings
				set[name](&settings, value)
				if err := settings.check("op"); err != nil {
					t.Errorf("check() error = %v", err)
				}
				var config streamConfig
				settings.apply(&config)
				if reflect.DeepEqual(config, streamConfig{}) || !settings.anyGiven() {
					t.Error("the setting did not reach the config")
				}
			})
		}
		for _, value := range tt.refused {
			t.Run(name+" refuses "+value, func(t *testing.T) {
				var settings StreamSettings
				set[name](&settings, value)
				err := settings.check("op")
				if err == nil || !strings.HasPrefix(err.Error(), "op: "+name+" must be ") {
					t.Fatalf("check() error = %v, want it to name %s", err, name)
				}
			})
		}
	}
	if (StreamSettings{}).anyGiven() {
		t.Error("anyGiven() is true for no setting")
	}
}

// TestStreamHeaders_Check_HoldsNamesAndValuesToGitLabsRule tries the names
// and values at the edge of what an HTTP header and GitLab's schema accept.
func TestStreamHeaders_Check_HoldsNamesAndValuesToGitLabsRule(t *testing.T) {
	tests := []struct {
		name    string
		headers []StreamHeaderUpdateInput
		want    string
	}{
		{name: "none"},
		{name: "a name of 255 characters", headers: []StreamHeaderUpdateInput{{Name: strings.Repeat("n", 255)}}},
		{name: "a name of 256", headers: []StreamHeaderUpdateInput{{Name: strings.Repeat("n", 256)}}, want: "headers[0].name must be"},
		{name: "a name with a colon", headers: []StreamHeaderUpdateInput{{Name: "ok"}, {Name: "a:b"}}, want: "headers[1].name must be"},
		{name: "a name twice", headers: []StreamHeaderUpdateInput{{Name: "X-A"}, {Name: "x-a"}}, want: "headers names x-a twice"},
		{name: "a value of 2000 characters", headers: []StreamHeaderUpdateInput{{Name: "X", Value: new(strings.Repeat("v", 2000))}}},
		{name: "a value of 2001", headers: []StreamHeaderUpdateInput{{Name: "X", Value: new(strings.Repeat("v", 2001))}}, want: "headers[0].value, of X,"},
		{name: "an empty value", headers: []StreamHeaderUpdateInput{{Name: "X", Value: new("")}}},
		{name: "a value with a space inside", headers: []StreamHeaderUpdateInput{{Name: "X", Value: new("Bearer é")}}},
		{name: "a value with a space at the end", headers: []StreamHeaderUpdateInput{{Name: "X", Value: new("sent-token ")}}, want: "headers[0].value, of X,"},
		{name: "a value with a line break", headers: []StreamHeaderUpdateInput{{Name: "X", Value: new("sent-token\r\nY: z")}}, want: "headers[0].value, of X,"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkStreamHeaders("op", tt.headers)
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Fatalf("checkStreamHeaders() error = %v, want %q", err, tt.want)
			}
			if err != nil {
				assertNoSecret(t, "the error", err.Error())
			}
		})
	}
	err := checkRemovedHeaders("op", []string{"X-A"}, []StreamHeaderUpdateInput{{Name: "x-a"}})
	if err == nil || !strings.Contains(err.Error(), "both name X-A") {
		t.Errorf("checkRemovedHeaders() error = %v, want the header both name", err)
	}
	if err = checkRemovedHeaders("op", []string{"X-B"}, []StreamHeaderUpdateInput{{Name: "x-a"}}); err != nil {
		t.Errorf("checkRemovedHeaders() error = %v for two headers", err)
	}
}

// TestCheckStreamSecret_HoldsItToItsCategory tries a secret at each limit of
// the category it is for.
func TestCheckStreamSecret_HoldsItToItsCategory(t *testing.T) {
	long := func(n int) *string { return new(strings.Repeat("s", n)) }
	tests := []struct {
		name, category string
		secret         *string
		refused        bool
	}{
		{name: "none", category: "aws"},
		{name: "http 15", category: "http", secret: long(15), refused: true},
		{name: "http 16", category: "http", secret: long(16)},
		{name: "http 24", category: "http", secret: long(24)},
		{name: "http 25", category: "http", secret: long(25), refused: true},
		{name: "http empty", category: "http", secret: new(""), refused: true},
		{name: "aws 1", category: "aws", secret: long(1)},
		{name: "aws blank", category: "aws", secret: new("  "), refused: true},
		{name: "gcp 4096", category: "gcp", secret: long(4096)},
		{name: "gcp 4097", category: "gcp", secret: long(4097), refused: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := checkStreamSecret("op", tt.category, tt.secret); (err != nil) != tt.refused {
				t.Errorf("checkStreamSecret() error = %v, want refused: %t", err, tt.refused)
			}
		})
	}
	if err := checkStreamName("op", long(streamMaxName)); err != nil {
		t.Errorf("checkStreamName() error = %v at the limit", err)
	}
}

// TestStreamConfig_EditHeaders_HoldsTheDestinationToGitLabsCeiling adds the
// last header a destination has room for and then one more.
func TestStreamConfig_EditHeaders_HoldsTheDestinationToGitLabsCeiling(t *testing.T) {
	config := streamConfig{Headers: map[string]streamConfigHeader{}}
	for i := range streamMaxHeaders - 1 {
		config.Headers[fmt.Sprintf("X-%d", i)] = streamConfigHeader{Value: "v"}
	}
	add := func(name string) error {
		_, err := config.editHeaders("op", []StreamHeaderUpdateInput{{Name: name, Value: new("v")}}, nil)
		return err
	}
	if err := add("X-Last"); err != nil || len(config.Headers) != streamMaxHeaders {
		t.Errorf("error = %v with %d headers, want the %d GitLab accepts", err, len(config.Headers), streamMaxHeaders)
	}
	if err := add("X-Over"); err == nil || !strings.Contains(err.Error(), "would have 21 custom headers") {
		t.Errorf("error = %v, want one header too many refused", err)
	}
}

// TestStreamConfig_EditHeaders_SaysWhichValuesAreLost sets a header to the
// value it has, to another and turned off, and removes one, and expects only
// the two values that are gone to be named.
func TestStreamConfig_EditHeaders_SaysWhichValuesAreLost(t *testing.T) {
	config := streamConfig{Headers: map[string]streamConfigHeader{
		"Same": {Value: "a", Active: true}, "Other": {Value: "b", Active: true}, "Off": {Value: "c", Active: true}, "Gone": {Value: "d"},
	}}
	edit, err := config.editHeaders("op", []StreamHeaderUpdateInput{
		{Name: "same", Value: new("a")}, {Name: "other", Value: new("z")}, {Name: "off", Active: new(false)}, {Name: "new", Value: new("n"), Active: new(false)},
	}, []string{"gone"})
	if err != nil {
		t.Fatal(err)
	}
	if want := (headerEdit{replaced: []string{"other"}, removed: []string{"Gone"}}); !reflect.DeepEqual(edit, want) {
		t.Errorf("edit = %+v, want %+v", edit, want)
	}
	want := map[string]streamConfigHeader{"same": {Value: "a", Active: true}, "other": {Value: "z", Active: true}, "off": {Value: "c"}, "new": {Value: "n"}}
	if !reflect.DeepEqual(config.Headers, want) {
		t.Errorf("headers = %+v, want %+v", config.Headers, want)
	}
}
