// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dotenv

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestRead_AFile_ReturnsWhatItSetsSorted verifies that the values come back
// as NAME=value entries in sorted order, quotes removed.
func TestRead_AFile_ReturnsWhatItSetsSorted(t *testing.T) {
	t.Parallel()
	name := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(name, []byte("ZETA=last\n# a comment\nALPHA=\"first value\"\nexport MIDDLE=m\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Read(name)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ALPHA=first value", "MIDDLE=m", "ZETA=last"}
	if !slices.Equal(got, want) {
		t.Errorf("Read = %q, want %q", got, want)
	}
}

// TestRead_WhatCannotBeRead_SaysWhyWithoutTheFile verifies the three ways a
// file is refused: absent, which a caller can tell apart, not a file, and not
// parsable, whose message quotes nothing of the file.
func TestRead_WhatCannotBeRead_SaysWhyWithoutTheFile(t *testing.T) {
	t.Parallel()
	t.Run("absent", func(t *testing.T) {
		t.Parallel()
		_, err := Read(filepath.Join(t.TempDir(), ".env"))
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Read of no file = %v, want fs.ErrNotExist", err)
		}
	})
	t.Run("a directory", func(t *testing.T) {
		t.Parallel()
		name := filepath.Join(t.TempDir(), ".env")
		if err := os.Mkdir(name, 0o750); err != nil {
			t.Fatal(err)
		}
		_, err := Read(name)
		if err == nil || !strings.HasPrefix(err.Error(), ".env could not be read: ") {
			t.Errorf("Read of a directory = %v, want .env could not be read", err)
		}
	})
	for _, tc := range []struct{ name, body string }{
		{"an unterminated quote", "TOKEN=\"glpat-secret\n"},
		{"a name alone", "TOKEN=glpat-secret\nLONELY"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			name := filepath.Join(t.TempDir(), ".env")
			if err := os.WriteFile(name, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Read(name)
			if !errors.Is(err, ErrParse) {
				t.Fatalf("Read = %v, want ErrParse", err)
			}
			if strings.Contains(err.Error(), "glpat-secret") {
				t.Errorf("the error quotes the file: %v", err)
			}
		})
	}
}

// TestLayerFile_AFileOrNone_LayersItOrAddsNothing verifies that an absent
// file leaves getenv as it is, a present one answers behind it, and one that
// does not parse is refused.
func TestLayerFile_AFileOrNone_LayersItOrAddsNothing(t *testing.T) {
	t.Parallel()
	env := func(name string) string { return map[string]string{"SET": "env"}[name] }
	dir := t.TempDir()
	t.Run("absent", func(t *testing.T) {
		t.Parallel()
		getenv, err := LayerFile(env, filepath.Join(dir, "absent.env"))
		if err != nil || getenv("SET") != "env" || getenv("FILE") != "" {
			t.Errorf("LayerFile of no file: err %v, SET %q, FILE %q", err, getenv("SET"), getenv("FILE"))
		}
	})
	t.Run("present", func(t *testing.T) {
		t.Parallel()
		name := filepath.Join(dir, "present.env")
		if err := os.WriteFile(name, []byte("SET=file\nFILE=file\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		getenv, err := LayerFile(env, name)
		if err != nil || getenv("SET") != "env" || getenv("FILE") != "file" {
			t.Errorf("LayerFile: err %v, SET %q, FILE %q", err, getenv("SET"), getenv("FILE"))
		}
	})
	t.Run("unparsable", func(t *testing.T) {
		t.Parallel()
		name := filepath.Join(dir, "broken.env")
		if err := os.WriteFile(name, []byte("A=\"open\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LayerFile(env, name); !errors.Is(err, ErrParse) {
			t.Errorf("LayerFile of a broken file = %v, want ErrParse", err)
		}
	})
}

// TestLayer_TheEnvironmentFirst_ThenTheFile verifies the precedence the make
// recipes had: a value the environment holds wins, an empty one falls through
// to the file, a name neither sets is empty, and an entry that is a name with
// no value, which sets nothing, leaves what an earlier one set.
func TestLayer_TheEnvironmentFirst_ThenTheFile(t *testing.T) {
	t.Parallel()
	env := map[string]string{"FROM_ENV": "env", "EMPTY": ""}
	getenv := Layer(func(name string) string { return env[name] }, []string{"EMPTY=file", "FROM_ENV=file", "ONLY_FILE=one", "ONLY_FILE=two", "ONLY_FILE"})
	for name, want := range map[string]string{"FROM_ENV": "env", "EMPTY": "file", "ONLY_FILE": "two", "NOWHERE": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := getenv(name); got != want {
				t.Errorf("getenv(%q) = %q, want %q", name, got, want)
			}
		})
	}
}
