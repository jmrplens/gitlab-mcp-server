// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package packageformats

import (
	"fmt"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// FormatDownloadMarkdown renders a downloaded package file as the card of
// one object; the bytes travel in the structured output.
func FormatDownloadMarkdown(out DownloadOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, downloadHeading(out.FileName))
	c.Field("File", out.FileName)
	c.Code("Content Type", out.ContentType)
	c.Code("Location", out.Location)
	c.Field("Size", fmt.Sprintf("%d bytes", out.SizeBytes))
	if out.ContentBase64 != "" {
		c.Note("_Content is base64-encoded in the structured JSON output._")
	}
	c.End(toolutil.HintAction(actionFileDownload, "download a file of any package type by its package and file IDs"))
	return b.String()
}

// downloadHeading names the card after the file, and after the resource
// alone when there is none.
func downloadHeading(fileName string) string {
	if strings.TrimSpace(fileName) == "" {
		return "Package File"
	}
	return "Package File: " + fileName
}

// FormatDocumentMarkdown renders a registry document in a fenced block sized
// so no run of backticks in it can close the block.
func FormatDocumentMarkdown(out DocumentOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, out.Document)
	c.Code("Content Type", out.ContentType)
	c.Field("Size", fmt.Sprintf("%d bytes", out.SizeBytes))
	c.Fence("Content", documentLanguage(out.ContentType), out.Content)
	c.End(toolutil.HintAction(actionNugetV2Find, "read every version of one package of the feed"))
	return b.String()
}

// documentLanguage is the fence language of a document: json or xml by its
// content type, text otherwise.
func documentLanguage(contentType string) string {
	switch {
	case strings.Contains(contentType, "json"):
		return "json"
	case strings.Contains(contentType, "xml"):
		return "xml"
	default:
		return "text"
	}
}

// FormatPingMarkdown renders a Conan remote's availability check.
func FormatPingMarkdown(out PingOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Conan Remote")
	c.Bool("Available", out.Available)
	c.Field("Capabilities", out.Capabilities)
	c.End(toolutil.HintAction(actionConanPing, "check a project's remote, or package.instance_conan_ping the instance's"))
	return b.String()
}

func init() {
	toolutil.RegisterMarkdown(FormatDownloadMarkdown)
	toolutil.RegisterMarkdown(FormatDocumentMarkdown)
	toolutil.RegisterMarkdown(FormatPingMarkdown)
}
