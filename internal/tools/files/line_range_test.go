// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// line_range_test.go holds the line cut repository.file_get makes when the
// caller passes start_line or end_line: how lines are counted, where each
// begins, and what is left out at the end of the range.
package files

import "testing"

// TestCountLines_CountsEveryTerminatedLineAndATrailingOne holds the line
// count a range is judged against: an empty file has none, every "\n" ends
// one, and text after the last "\n" is one more.
func TestCountLines_CountsEveryTerminatedLineAndATrailingOne(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    int
	}{
		{name: "empty", content: "", want: 0},
		{name: "one line with newline", content: "a\n", want: 1},
		{name: "one line without newline", content: "a", want: 1},
		{name: "a lone newline is one empty line", content: "\n", want: 1},
		{name: "two lines, the last unterminated", content: "a\nb", want: 2},
		{name: "CRLF counts once per line", content: "a\r\nb\r\n", want: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := countLines(tt.content); got != tt.want {
				t.Errorf("countLines(%q) = %d, want %d", tt.content, got, tt.want)
			}
		})
	}
}

// TestCutLines_EndsAtTheRangesLastLine holds the cut to the lines asked for
// and their breaks, without the terminator of the last one, whether that
// line ends the file or not, and whether it ends in "\n", "\r\n" or nothing.
// A "\r" that is not part of a line's terminator is kept.
func TestCutLines_EndsAtTheRangesLastLine(t *testing.T) {
	tests := []struct {
		name       string
		content    string
		start, end int
		want       lineCut
	}{
		{name: "whole file by defaults", content: "a\nb\n", want: lineCut{content: "a\nb", start: 1, end: 2, total: 2}},
		{name: "inner line", content: "a\nb\nc\n", start: 2, end: 2, want: lineCut{content: "b", start: 2, end: 2, total: 3}},
		{name: "empty line in range", content: "a\n\nc\n", start: 2, end: 2, want: lineCut{content: "", start: 2, end: 2, total: 3}},
		{name: "CRLF inner", content: "a\r\nb\r\nc\r\n", start: 1, end: 2, want: lineCut{content: "a\r\nb", start: 1, end: 2, total: 3}},
		{name: "unterminated last line keeps a stray CR", content: "a\nb\r", start: 2, want: lineCut{content: "b\r", start: 2, end: 2, total: 2}},
		{name: "end past the last line", content: "a\nb", start: 1, end: 10, want: lineCut{content: "a\nb", start: 1, end: 2, total: 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := cutLines(tt.content, tt.start, tt.end)
			if err != nil {
				t.Fatalf("cutLines() unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("cutLines(%q, %d, %d) = %+v, want %+v", tt.content, tt.start, tt.end, got, tt.want)
			}
		})
	}
}

// TestCheckLineRange_AcceptsWhatOnlyTheFileCanJudge holds the checks made
// before the request to the ranges no file can answer: a whole read, a range
// over a text file, and a start past any file's end all pass, since only the
// file's length can refuse the last.
func TestCheckLineRange_AcceptsWhatOnlyTheFileCanJudge(t *testing.T) {
	tests := []struct {
		name  string
		input GetInput
	}{
		{name: "no range on an image", input: GetInput{FilePath: "logo.png"}},
		{name: "range on a text file", input: GetInput{FilePath: "src/main.go", StartLine: 1, EndLine: 1}},
		{name: "start far past any end", input: GetInput{FilePath: "README", StartLine: 1 << 30}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := checkLineRange(tt.input); err != nil {
				t.Errorf("checkLineRange(%+v) = %v, want nil", tt.input, err)
			}
		})
	}
}
