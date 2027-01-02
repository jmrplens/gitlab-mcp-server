// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// StringOrInt is a string type that accepts both JSON strings and JSON numbers
// during unmarshalling. It always stores the value as a string internally.
// This is needed because LLMs frequently send numeric IDs (e.g. 405) as JSON
// numbers rather than strings, even when the schema declares "type": "string".
type StringOrInt string

// String returns the underlying string value.
func (s StringOrInt) String() string {
	return string(s)
}

// UnmarshalJSON implements [json.Unmarshaler] to accept both JSON strings
// (e.g. "405", "group/project") and JSON numbers (e.g. 405, 42.0).
func (s *StringOrInt) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || string(data) == "null" {
		return nil
	}

	// Try string first (most common expected case).
	var str string
	if err := json.Unmarshal(data, &str); err == nil {
		*s = StringOrInt(str)
		return nil
	}

	// Try number (LLMs often send numeric IDs as JSON numbers).
	var num json.Number
	if err := json.Unmarshal(data, &num); err == nil {
		integer, parseErr := integerFromString(num.String())
		if parseErr == nil {
			*s = StringOrInt(strconv.FormatInt(integer, 10))
			return nil
		}
	}

	return fmt.Errorf("StringOrInt: cannot unmarshal %s into string or number", string(data))
}

// MarshalJSON implements [json.Marshaler] to always output a JSON string.
func (s StringOrInt) MarshalJSON() ([]byte, error) {
	return json.Marshal(string(s))
}

// Int64 parses the stored string as a base-10 integer and returns it.
// Returns 0 and an error if the value is empty or not a valid integer.
func (s StringOrInt) Int64() (int64, error) {
	if s == "" {
		return 0, errors.New("StringOrInt: empty value")
	}
	return strconv.ParseInt(string(s), 10, 64)
}

// NumberOrWord reads a filter GitLab takes as a number or as one of a few
// words: the digits of a number of at least lowest, or the word in GitLab's
// spelling whatever the caller's capitals. It reads a filter left out as
// empty, and reports whether the value is one of the two.
func NumberOrWord(value StringOrInt, lowest int64, words []string) (string, bool) {
	text := strings.TrimSpace(value.String())
	if text == "" {
		return "", true
	}
	for _, word := range words {
		if strings.EqualFold(text, word) {
			return word, true
		}
	}
	number, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return "", false
	}
	return strconv.FormatInt(number, 10), number >= lowest
}
