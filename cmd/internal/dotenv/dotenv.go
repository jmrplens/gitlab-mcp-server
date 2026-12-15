// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dotenv

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/joho/godotenv"
)

// ErrParse is what [Read] returns for a file it cannot parse, without the
// parser's own text, which would quote the file.
var ErrParse = errors.New(".env could not be parsed: a line is not NAME=value or a quoted value does not end (the file is not shown, since it holds secrets)")

// Read returns what the .env file at name sets, sorted, as [os.Environ] writes
// it. A file that does not exist is an error that satisfies
// errors.Is(err, fs.ErrNotExist), so a caller that can do without the file
// tells it from one that cannot be read; a file that is not a readable file is
// ".env could not be read" with the error of the file, and one that does not
// parse is [ErrParse].
func Read(name string) ([]string, error) {
	values, err := godotenv.Read(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if unread, ok := errors.AsType[*fs.PathError](err); ok {
		return nil, fmt.Errorf(".env could not be read: %w", unread)
	}
	// The parser reads a name alone at the end of the file as a value that has
	// no name.
	if _, nameless := values[""]; err != nil || nameless {
		return nil, ErrParse
	}
	set := make([]string, 0, len(values))
	for variable, value := range values {
		set = append(set, variable+"="+value)
	}
	slices.Sort(set)
	return set, nil
}

// LayerFile is [Layer] over the .env file at name, for a command that can run
// without one: a file that does not exist adds nothing, and one that cannot be
// read or parsed is the error [Read] returns.
func LayerFile(getenv func(string) string, name string) (func(string) string, error) {
	set, err := Read(name)
	if errors.Is(err, fs.ErrNotExist) {
		return getenv, nil
	}
	if err != nil {
		return nil, err
	}
	return Layer(getenv, set), nil
}

// Layer returns a getenv that answers what getenv answers, and what set, a
// list [Read] returned, gives the name when getenv answers nothing: a value
// the environment holds wins over the file, as a variable exported before a
// shell sources .env would not, which is why the recipes this replaces
// checked the make command line and the environment first. The last entry of
// a name set holds twice wins.
func Layer(getenv func(string) string, set []string) func(string) string {
	return func(name string) string {
		if value := getenv(name); value != "" {
			return value
		}
		value := ""
		for _, entry := range set {
			if key, v, ok := strings.Cut(entry, "="); ok && key == name {
				value = v
			}
		}
		return value
	}
}
