// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// mavenDownloadPath is the route a Maven client downloads a file through a
// Maven virtual registry from: the registry's ID, then the file's path in
// the repository layout, its slashes kept.
const mavenDownloadPath = "virtual_registries/packages/maven/%d/%s"

// The operation the download errors name, and what they say.
const (
	opMavenDownload       = "download maven package file through a virtual registry"
	errPathTraversal      = "path must not hold an empty, '.' or '..' segment"
	hintMavenDownloadSize = "the file is larger than one response carries: download it with a Maven client pointed at the registry's URL instead"
)

// MavenDownloadInput names a Maven virtual registry and the file to
// download through it.
type MavenDownloadInput struct {
	RegistryID int64  `json:"registry_id" jsonschema:"Maven virtual registry ID,required"`
	Path       string `json:"path" jsonschema:"Path of the file in the Maven repository layout, such as com/example/app/1.0/app-1.0.jar or com/example/app/maven-metadata.xml,required"`
}

// MavenDownloadOutput is the file a Maven virtual registry answered with,
// from its cache or from the first upstream that had it, as base64.
type MavenDownloadOutput struct {
	toolutil.HintableOutput
	RegistryID    int64  `json:"registry_id"`
	Path          string `json:"path"`
	ContentType   string `json:"content_type,omitempty"`
	ContentBase64 string `json:"content_base64"`
	SizeBytes     int    `json:"size_bytes"`
}

// DownloadMavenFile downloads a Maven package file through a Maven virtual
// registry, through GET /virtual_registries/packages/maven/:id/*path, read
// under the shared download ceiling ([toolutil.MaxDownloadBytes]) so a file
// over it is refused rather than truncated. The registry answers from its
// cache, or asks its upstreams in priority order and caches what the first
// one that has the file answers.
func DownloadMavenFile(ctx context.Context, client *gitlabclient.Client, in MavenDownloadInput) (MavenDownloadOutput, error) {
	if err := checkID(opMavenDownload, fieldRegistryID, in.RegistryID); err != nil {
		return MavenDownloadOutput{}, err
	}
	path := strings.TrimPrefix(strings.TrimSpace(in.Path), "/")
	if path == "" {
		return MavenDownloadOutput{}, toolutil.ErrRequiredString(opMavenDownload, "path")
	}
	if slices.ContainsFunc(strings.Split(path, "/"), func(segment string) bool {
		return segment == "" || segment == "." || segment == ".."
	}) {
		return MavenDownloadOutput{}, errors.New(opMavenDownload + ": " + errPathTraversal)
	}
	var body bytes.Buffer
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	resp, err := send(limited, client, http.MethodGet, fmt.Sprintf(mavenDownloadPath, in.RegistryID, toolutil.EscapePathSegments(path)), nil, &body)
	if err != nil {
		if toolutil.IsDownloadTooLarge(err) {
			return MavenDownloadOutput{}, toolutil.WrapErrWithHint(opMavenDownload, err, hintMavenDownloadSize)
		}
		return MavenDownloadOutput{}, refusal(opMavenDownload, err, false)
	}
	data := body.Bytes()
	return MavenDownloadOutput{
		RegistryID:    in.RegistryID,
		Path:          path,
		ContentType:   resp.Header.Get("Content-Type"),
		ContentBase64: base64.StdEncoding.EncodeToString(data),
		SizeBytes:     len(data),
	}, nil
}
