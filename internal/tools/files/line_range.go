// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package files

import (
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// lineCut is the part of a text file repository.file_get answers when the
// caller passed start_line or end_line: content holds lines start to end,
// both 1-based and inclusive, of a file of total lines.
type lineCut struct {
	content    string
	start, end int
	total      int
}

// wantsLineRange reports whether the caller asked repository.file_get for a
// part of the file rather than the whole of it.
func (input GetInput) wantsLineRange() bool {
	return input.StartLine != 0 || input.EndLine != 0
}

// checkLineRange refuses, before anything is sent, the ranges no file can
// answer: a line below 1, an end before its start, and any range over a file
// that is read as an image or a binary, whose content is never text to cut.
// GitLab's files API takes no range, so the cut is made here once the file
// is read, and a range that only the file's length can judge is left to
// [cutLines].
func checkLineRange(input GetInput) error {
	if input.StartLine < 0 {
		return fmt.Errorf("fileGet: start_line is a 1-based line number, got %d", input.StartLine)
	}
	if input.EndLine < 0 {
		return fmt.Errorf("fileGet: end_line is a 1-based line number, got %d", input.EndLine)
	}
	if input.StartLine > 0 && input.EndLine > 0 && input.EndLine < input.StartLine {
		return fmt.Errorf("fileGet: end_line (%d) is before start_line (%d). Pass an end_line at or after start_line", input.EndLine, input.StartLine)
	}
	if !input.wantsLineRange() {
		return nil
	}
	name := path.Base(input.FilePath)
	if category := contentCategory(toolutil.ImageMIMEType(name), toolutil.IsBinaryFile(name)); category != categoryText {
		return fmt.Errorf("fileGet: start_line and end_line select lines of a text file, and %q is read as %s. Leave them out to read the file whole", input.FilePath, category)
	}
	return nil
}

// cutLines returns lines start to end of content, 1-based and inclusive, where
// a start of 0 means the first line and an end of 0, or one past the last
// line, means the last line. A line ends at "\n", and a final line with no
// newline is a line; the terminator of the range's last line is left out
// ("\r\n" as a whole), so the cut holds the lines and the breaks between
// them. A start past the last line is refused with the file's line count,
// since an empty answer would read as lines that exist and are blank; when
// the caller passed no start, which only an empty file can leave without a
// first line, the refusal says the file is empty rather than naming a
// start_line the caller never sent.
func cutLines(content string, start, end int) (lineCut, error) {
	total := countLines(content)
	if start == 0 && total == 0 {
		return lineCut{}, errors.New("fileGet: the file is empty (0 lines), so no line range can be read. Leave start_line and end_line out to read it")
	}
	if start == 0 {
		start = 1
	}
	if start > total {
		return lineCut{}, fmt.Errorf("fileGet: start_line %d is past the end of the file, which has %s", start, lineCount(total))
	}
	if end == 0 || end > total {
		end = total
	}
	from := lineOffset(content, start)
	to := len(content)
	if end < total {
		to = lineOffset(content, end+1)
	}
	cut := strings.TrimSuffix(content[from:to], "\n")
	if len(cut) < to-from {
		cut = strings.TrimSuffix(cut, "\r")
	}
	return lineCut{content: cut, start: start, end: end, total: total}, nil
}

// lineCount writes a number of lines as "1 line" or "n lines".
func lineCount(n int) string {
	if n == 1 {
		return "1 line"
	}
	return strconv.Itoa(n) + " lines"
}

// countLines counts the lines of content: every "\n" ends one, and text after
// the last "\n" is one more.
func countLines(content string) int {
	n := strings.Count(content, "\n")
	if content != "" && !strings.HasSuffix(content, "\n") {
		n++
	}
	return n
}

// lineOffset returns the byte offset at which line n (1-based) of content
// begins. It is called only with a line the content holds.
func lineOffset(content string, n int) int {
	offset := 0
	for range n - 1 {
		offset += strings.IndexByte(content[offset:], '\n') + 1
	}
	return offset
}
